import base64
import hashlib
import hmac
import os
import re
import secrets
import shutil
import sqlite3
import tempfile
import time
from contextlib import contextmanager
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Optional

from fastapi import Depends, FastAPI, Header, HTTPException, Request
from fastapi.responses import FileResponse, HTMLResponse, JSONResponse
from fastapi.staticfiles import StaticFiles
from pydantic import BaseModel, Field

DATA_DIR = Path(os.environ.get("RELAY_DATA_DIR", "/data"))
DB_PATH = DATA_DIR / "relay.db"
SSH_SYNC_FILE = Path(os.environ.get("RELAY_SSH_SYNC_FILE", "/ssh-sync/device_keys.pub"))
STATIC_DIR = Path("/app/static")
DL_DIR = Path("/app/downloads")

LOCK_STALE_SECONDS = int(os.environ.get("RELAY_LOCK_STALE_SECONDS", str(4 * 3600)))
RATE_LIMIT_WINDOW = 900  # 15 min
RATE_LIMIT_MAX_FAILURES = 8

SSH_KEY_RE = re.compile(r"^ssh-(ed25519|rsa) [A-Za-z0-9+/=]{32,1024}( [A-Za-z0-9._@+-]{1,128})?$")
SLUG_RE = re.compile(r"^[a-z0-9][a-z0-9_-]{0,62}$")

app = FastAPI(title="AI Relay Hub", version="1.0.0", docs_url=None, redoc_url=None)


def utc_now() -> str:
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def utc_ts() -> int:
    return int(time.time())


def hash_secret(secret_str: str, salt_hex: str) -> str:
    dk = hashlib.pbkdf2_hmac("sha256", secret_str.encode("utf-8"), bytes.fromhex(salt_hex), 100_000, dklen=32)
    return dk.hex()


def hash_token(token: str) -> str:
    return hashlib.sha256(token.encode("utf-8")).hexdigest()


@contextmanager
def get_db():
    DATA_DIR.mkdir(parents=True, exist_ok=True)
    conn = sqlite3.connect(str(DB_PATH), timeout=30.0)
    conn.row_factory = sqlite3.Row
    conn.execute("PRAGMA journal_mode=WAL;")
    conn.execute("PRAGMA foreign_keys=ON;")
    try:
        yield conn
        conn.commit()
    except Exception:
        conn.rollback()
        raise
    finally:
        conn.close()


def init_db():
    with get_db() as conn:
        conn.executescript(
            """
            CREATE TABLE IF NOT EXISTS vault (
                id INTEGER PRIMARY KEY CHECK (id = 1),
                salt_hex TEXT NOT NULL,
                kdf_iterations INTEGER NOT NULL,
                auth_salt_hex TEXT NOT NULL,
                auth_key_hash TEXT NOT NULL,
                ciphertext_b64 TEXT NOT NULL,
                nonce_b64 TEXT NOT NULL,
                updated_at TEXT NOT NULL
            );

            CREATE TABLE IF NOT EXISTS devices (
                id TEXT PRIMARY KEY,
                name TEXT NOT NULL,
                os TEXT NOT NULL DEFAULT '',
                role TEXT NOT NULL CHECK (role IN ('full', 'log_only', 'readonly')),
                token_hash TEXT NOT NULL UNIQUE,
                ssh_pubkey TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL,
                last_seen TEXT NOT NULL,
                revoked_at TEXT
            );

            CREATE TABLE IF NOT EXISTS projects (
                slug TEXT PRIMARY KEY,
                title TEXT NOT NULL,
                status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'paused', 'done', 'archived')),
                repo_url TEXT NOT NULL DEFAULT '',
                default_branch TEXT NOT NULL DEFAULT 'main',
                lock_device_id TEXT,
                lock_device_name TEXT,
                lock_agent TEXT,
                lock_since TEXT,
                lock_heartbeat_ts INTEGER,
                state_ciphertext_b64 TEXT,
                state_nonce_b64 TEXT,
                state_updated_at TEXT,
                created_at TEXT NOT NULL,
                updated_at TEXT NOT NULL
            );

            CREATE TABLE IF NOT EXISTS journal (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                project_slug TEXT NOT NULL REFERENCES projects(slug) ON DELETE CASCADE,
                device_id TEXT NOT NULL,
                device_name TEXT NOT NULL,
                agent TEXT NOT NULL DEFAULT '',
                commit_sha TEXT NOT NULL DEFAULT '',
                branch TEXT NOT NULL DEFAULT '',
                ciphertext_b64 TEXT NOT NULL,
                nonce_b64 TEXT NOT NULL,
                created_at TEXT NOT NULL
            );

            CREATE INDEX IF NOT EXISTS idx_journal_project ON journal(project_slug, id DESC);

            CREATE TABLE IF NOT EXISTS auth_failures (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                ip TEXT NOT NULL,
                ts INTEGER NOT NULL
            );
            CREATE INDEX IF NOT EXISTS idx_auth_failures_ip_ts ON auth_failures(ip, ts);
            """
        )


def sync_ssh_keys(conn: sqlite3.Connection):
    """Write all active full-trust device SSH public keys to the host-synced file."""
    try:
        SSH_SYNC_FILE.parent.mkdir(parents=True, exist_ok=True)
        rows = conn.execute(
            "SELECT ssh_pubkey FROM devices WHERE role = 'full' AND revoked_at IS NULL AND ssh_pubkey != ''"
        ).fetchall()
        lines = []
        for r in rows:
            key = r["ssh_pubkey"].strip()
            if SSH_KEY_RE.match(key):
                lines.append(key)
        tmp = SSH_SYNC_FILE.with_suffix(".tmp")
        tmp.write_text("\n".join(lines) + ("\n" if lines else ""), encoding="utf-8")
        os.replace(tmp, SSH_SYNC_FILE)
    except Exception:
        # Don't fail API if sync path is unavailable in local dev
        pass


def client_ip(request: Request) -> str:
    fwd = request.headers.get("x-forwarded-for")
    if fwd:
        return fwd.split(",")[0].strip()
    return request.client.host if request.client else "unknown"


def check_rate_limit(conn: sqlite3.Connection, ip: str):
    cutoff = utc_ts() - RATE_LIMIT_WINDOW
    conn.execute("DELETE FROM auth_failures WHERE ts < ?", (cutoff,))
    cnt = conn.execute("SELECT COUNT(*) FROM auth_failures WHERE ip = ? AND ts >= ?", (ip, cutoff)).fetchone()[0]
    if cnt >= RATE_LIMIT_MAX_FAILURES:
        raise HTTPException(status_code=429, detail="Too many failed authentication attempts. Try again later.")


def record_auth_failure(conn: sqlite3.Connection, ip: str):
    conn.execute("INSERT INTO auth_failures (ip, ts) VALUES (?, ?)", (ip, utc_ts()))


def verify_master_auth(conn: sqlite3.Connection, auth_key_hex: str, ip: str) -> sqlite3.Row:
    check_rate_limit(conn, ip)
    row = conn.execute("SELECT * FROM vault WHERE id = 1").fetchone()
    if not row:
        raise HTTPException(status_code=404, detail="Vault not initialized yet")
    candidate = hash_secret(auth_key_hex, row["auth_salt_hex"])
    if not hmac.compare_digest(candidate, row["auth_key_hash"]):
        record_auth_failure(conn, ip)
        conn.commit()
        raise HTTPException(status_code=401, detail="Invalid master passphrase")
    return row


def require_device(authorization: Optional[str] = Header(default=None)) -> dict[str, Any]:
    if not authorization or not authorization.startswith("Bearer "):
        raise HTTPException(status_code=401, detail="Missing Bearer token")
    token = authorization[7:].strip()
    if not token:
        raise HTTPException(status_code=401, detail="Empty Bearer token")
    th = hash_token(token)
    with get_db() as conn:
        row = conn.execute("SELECT * FROM devices WHERE token_hash = ?", (th,)).fetchone()
        if not row or row["revoked_at"] is not None:
            raise HTTPException(status_code=401, detail="Invalid or revoked device token")
        conn.execute("UPDATE devices SET last_seen = ? WHERE id = ?", (utc_now(), row["id"]))
        return dict(row)


def require_role(device: dict[str, Any], allowed: set[str]):
    if device["role"] not in allowed:
        raise HTTPException(status_code=403, detail=f"Role '{device['role']}' does not have permission for this action")


def is_lock_active(proj: sqlite3.Row) -> bool:
    if not proj["lock_device_id"] or not proj["lock_heartbeat_ts"]:
        return False
    return (utc_ts() - int(proj["lock_heartbeat_ts"])) < LOCK_STALE_SECONDS


def format_project(proj: sqlite3.Row, include_state: bool = False) -> dict[str, Any]:
    active = is_lock_active(proj)
    out: dict[str, Any] = {
        "slug": proj["slug"],
        "title": proj["title"],
        "status": proj["status"],
        "repo_url": proj["repo_url"],
        "default_branch": proj["default_branch"],
        "lock": (
            {
                "device_id": proj["lock_device_id"],
                "device_name": proj["lock_device_name"],
                "agent": proj["lock_agent"],
                "since": proj["lock_since"],
                "heartbeat_ts": proj["lock_heartbeat_ts"],
            }
            if active
            else None
        ),
        "state_updated_at": proj["state_updated_at"],
        "created_at": proj["created_at"],
        "updated_at": proj["updated_at"],
    }
    if include_state:
        out["state"] = (
            {
                "ciphertext_b64": proj["state_ciphertext_b64"],
                "nonce_b64": proj["state_nonce_b64"],
                "updated_at": proj["state_updated_at"],
            }
            if proj["state_ciphertext_b64"]
            else None
        )
    return out


# ---------------- Models ----------------


class VaultInitReq(BaseModel):
    salt_hex: str = Field(..., min_length=32, max_length=128)
    kdf_iterations: int = Field(default=310000, ge=100000, le=2000000)
    auth_key_hex: str = Field(..., min_length=64, max_length=128)
    ciphertext_b64: str
    nonce_b64: str


class VaultUpdateReq(BaseModel):
    auth_key_hex: str
    ciphertext_b64: str
    nonce_b64: str


class EnrollReq(BaseModel):
    auth_key_hex: str
    device_name: str = Field(..., min_length=1, max_length=80)
    os: str = Field(default="unknown", max_length=40)
    role: str = Field(default="full", pattern="^(full|log_only|readonly)$")
    ssh_pubkey: str = Field(default="", max_length=1200)


class ScopedDeviceReq(BaseModel):
    device_name: str = Field(..., min_length=1, max_length=80)
    role: str = Field(..., pattern="^(log_only|readonly)$")


class ProjectCreateReq(BaseModel):
    slug: str = Field(..., min_length=1, max_length=63)
    title: str = Field(..., min_length=1, max_length=160)
    repo_url: str = Field(default="", max_length=300)
    default_branch: str = Field(default="main", max_length=80)
    status: str = Field(default="active", pattern="^(active|paused|done|archived)$")


class StateUpdateReq(BaseModel):
    ciphertext_b64: str
    nonce_b64: str
    status: Optional[str] = Field(default=None, pattern="^(active|paused|done|archived)$")
    repo_url: Optional[str] = Field(default=None, max_length=300)
    title: Optional[str] = Field(default=None, max_length=160)


class JournalAddReq(BaseModel):
    agent: str = Field(default="", max_length=60)
    commit_sha: str = Field(default="", max_length=64)
    branch: str = Field(default="", max_length=100)
    ciphertext_b64: str
    nonce_b64: str


class ClaimReq(BaseModel):
    agent: str = Field(default="", max_length=60)
    force: bool = False


# ---------------- Lifecycle ----------------


@app.on_event("startup")
def on_startup():
    init_db()
    with get_db() as conn:
        sync_ssh_keys(conn)


# ---------------- Routes ----------------


@app.get("/health")
def health():
    return {"ok": True, "time": utc_now()}


@app.get("/api/v1/vault/meta")
def vault_meta():
    with get_db() as conn:
        row = conn.execute("SELECT salt_hex, kdf_iterations, updated_at FROM vault WHERE id = 1").fetchone()
        if not row:
            return {"initialized": False}
        return {
            "initialized": True,
            "salt_hex": row["salt_hex"],
            "kdf_iterations": row["kdf_iterations"],
            "updated_at": row["updated_at"],
        }


@app.post("/api/v1/vault/init")
def vault_init(req: VaultInitReq):
    with get_db() as conn:
        exists = conn.execute("SELECT 1 FROM vault WHERE id = 1").fetchone()
        if exists:
            raise HTTPException(status_code=409, detail="Vault already initialized. Use PUT /api/v1/vault to update.")
        auth_salt_hex = secrets.token_hex(16)
        auth_key_hash = hash_secret(req.auth_key_hex, auth_salt_hex)
        conn.execute(
            """
            INSERT INTO vault (id, salt_hex, kdf_iterations, auth_salt_hex, auth_key_hash, ciphertext_b64, nonce_b64, updated_at)
            VALUES (1, ?, ?, ?, ?, ?, ?, ?)
            """,
            (req.salt_hex, req.kdf_iterations, auth_salt_hex, auth_key_hash, req.ciphertext_b64, req.nonce_b64, utc_now()),
        )
    return {"ok": True}


@app.put("/api/v1/vault")
def vault_update(req: VaultUpdateReq, request: Request):
    ip = client_ip(request)
    with get_db() as conn:
        verify_master_auth(conn, req.auth_key_hex, ip)
        conn.execute(
            "UPDATE vault SET ciphertext_b64 = ?, nonce_b64 = ?, updated_at = ? WHERE id = 1",
            (req.ciphertext_b64, req.nonce_b64, utc_now()),
        )
    return {"ok": True}


@app.post("/api/v1/enroll")
def enroll_device(req: EnrollReq, request: Request):
    ip = client_ip(request)
    pubkey = req.ssh_pubkey.strip()
    if pubkey and not SSH_KEY_RE.match(pubkey):
        raise HTTPException(status_code=400, detail="Invalid SSH public key format (use ssh-ed25519 or ssh-rsa)")

    with get_db() as conn:
        vault = verify_master_auth(conn, req.auth_key_hex, ip)
        device_id = "dev_" + secrets.token_hex(6)
        device_token = "rly_" + secrets.token_urlsafe(36)
        now = utc_now()
        conn.execute(
            """
            INSERT INTO devices (id, name, os, role, token_hash, ssh_pubkey, created_at, last_seen)
            VALUES (?, ?, ?, ?, ?, ?, ?, ?)
            """,
            (device_id, req.device_name, req.os, req.role, hash_token(device_token), pubkey if req.role == "full" else "", now, now),
        )
        if req.role == "full" and pubkey:
            sync_ssh_keys(conn)

        resp: dict[str, Any] = {
            "device_id": device_id,
            "device_name": req.device_name,
            "role": req.role,
            "device_token": device_token,
        }
        if req.role == "full":
            resp["vault"] = {
                "ciphertext_b64": vault["ciphertext_b64"],
                "nonce_b64": vault["nonce_b64"],
                "updated_at": vault["updated_at"],
            }
        return resp


@app.get("/api/v1/whoami")
def whoami(device: dict[str, Any] = Depends(require_device)):
    return {
        "device_id": device["id"],
        "device_name": device["name"],
        "os": device["os"],
        "role": device["role"],
        "created_at": device["created_at"],
        "last_seen": device["last_seen"],
    }


@app.get("/api/v1/devices")
def list_devices(device: dict[str, Any] = Depends(require_device)):
    require_role(device, {"full"})
    with get_db() as conn:
        rows = conn.execute(
            "SELECT id, name, os, role, ssh_pubkey != '' AS has_ssh, created_at, last_seen, revoked_at FROM devices ORDER BY created_at DESC"
        ).fetchall()
        return {"devices": [dict(r) for r in rows]}


@app.post("/api/v1/devices/create-scoped")
def create_scoped_device(req: ScopedDeviceReq, device: dict[str, Any] = Depends(require_device)):
    require_role(device, {"full"})
    device_id = "dev_" + secrets.token_hex(6)
    device_token = "rly_" + secrets.token_urlsafe(36)
    now = utc_now()
    with get_db() as conn:
        conn.execute(
            """
            INSERT INTO devices (id, name, os, role, token_hash, ssh_pubkey, created_at, last_seen)
            VALUES (?, ?, ?, ?, ?, '', ?, ?)
            """,
            (device_id, req.device_name, "scoped", req.role, hash_token(device_token), now, now),
        )
    return {
        "device_id": device_id,
        "device_name": req.device_name,
        "role": req.role,
        "device_token": device_token,
    }


@app.post("/api/v1/devices/{device_id}/revoke")
def revoke_device(device_id: str, device: dict[str, Any] = Depends(require_device)):
    require_role(device, {"full"})
    with get_db() as conn:
        cur = conn.execute("UPDATE devices SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL", (utc_now(), device_id))
        if cur.rowcount == 0:
            raise HTTPException(status_code=404, detail="Device not found or already revoked")
        sync_ssh_keys(conn)
    return {"ok": True, "revoked_device_id": device_id}


@app.get("/api/v1/projects")
def list_projects(include_archived: bool = False, device: dict[str, Any] = Depends(require_device)):
    with get_db() as conn:
        if include_archived:
            rows = conn.execute("SELECT * FROM projects ORDER BY updated_at DESC").fetchall()
        else:
            rows = conn.execute("SELECT * FROM projects WHERE status != 'archived' ORDER BY updated_at DESC").fetchall()
        counts = dict(
            conn.execute("SELECT project_slug, COUNT(*) FROM journal GROUP BY project_slug").fetchall()
        )
        items = []
        for r in rows:
            item = format_project(r, include_state=False)
            item["journal_count"] = counts.get(r["slug"], 0)
            items.append(item)
        return {"projects": items}


@app.post("/api/v1/projects")
def create_project(req: ProjectCreateReq, device: dict[str, Any] = Depends(require_device)):
    require_role(device, {"full", "log_only"})
    slug = req.slug.strip().lower()
    if not SLUG_RE.match(slug):
        raise HTTPException(status_code=400, detail="Project slug must match ^[a-z0-9][a-z0-9_-]{0,62}$")
    now = utc_now()
    with get_db() as conn:
        exists = conn.execute("SELECT 1 FROM projects WHERE slug = ?", (slug,)).fetchone()
        if exists:
            raise HTTPException(status_code=409, detail="Project already exists")
        conn.execute(
            """
            INSERT INTO projects (slug, title, status, repo_url, default_branch, created_at, updated_at)
            VALUES (?, ?, ?, ?, ?, ?, ?)
            """,
            (slug, req.title, req.status, req.repo_url, req.default_branch, now, now),
        )
        row = conn.execute("SELECT * FROM projects WHERE slug = ?", (slug,)).fetchone()
        return {"project": format_project(row, include_state=True)}


@app.get("/api/v1/projects/{slug}")
def get_project(slug: str, limit: int = 30, device: dict[str, Any] = Depends(require_device)):
    limit = max(1, min(limit, 200))
    with get_db() as conn:
        row = conn.execute("SELECT * FROM projects WHERE slug = ?", (slug,)).fetchone()
        if not row:
            raise HTTPException(status_code=404, detail="Project not found")
        jrows = conn.execute(
            """
            SELECT id, device_id, device_name, agent, commit_sha, branch, ciphertext_b64, nonce_b64, created_at
            FROM journal WHERE project_slug = ? ORDER BY id DESC LIMIT ?
            """,
            (slug, limit),
        ).fetchall()
        return {
            "project": format_project(row, include_state=True),
            "journal": [dict(j) for j in reversed(jrows)],
        }


@app.put("/api/v1/projects/{slug}/state")
def update_state(slug: str, req: StateUpdateReq, device: dict[str, Any] = Depends(require_device)):
    require_role(device, {"full", "log_only"})
    now = utc_now()
    with get_db() as conn:
        row = conn.execute("SELECT * FROM projects WHERE slug = ?", (slug,)).fetchone()
        if not row:
            raise HTTPException(status_code=404, detail="Project not found")
        fields = ["state_ciphertext_b64 = ?", "state_nonce_b64 = ?", "state_updated_at = ?", "updated_at = ?"]
        vals: list[Any] = [req.ciphertext_b64, req.nonce_b64, now, now]
        if req.status is not None:
            fields.append("status = ?")
            vals.append(req.status)
        if req.repo_url is not None:
            fields.append("repo_url = ?")
            vals.append(req.repo_url)
        if req.title is not None:
            fields.append("title = ?")
            vals.append(req.title)
        if row["lock_device_id"] == device["id"]:
            fields.append("lock_heartbeat_ts = ?")
            vals.append(utc_ts())
        vals.append(slug)
        conn.execute(f"UPDATE projects SET {', '.join(fields)} WHERE slug = ?", vals)
    return {"ok": True, "updated_at": now}


@app.post("/api/v1/projects/{slug}/journal")
def add_journal(slug: str, req: JournalAddReq, device: dict[str, Any] = Depends(require_device)):
    require_role(device, {"full", "log_only"})
    now = utc_now()
    with get_db() as conn:
        row = conn.execute("SELECT * FROM projects WHERE slug = ?", (slug,)).fetchone()
        if not row:
            raise HTTPException(status_code=404, detail="Project not found")
        cur = conn.execute(
            """
            INSERT INTO journal (project_slug, device_id, device_name, agent, commit_sha, branch, ciphertext_b64, nonce_b64, created_at)
            VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
            """,
            (slug, device["id"], device["name"], req.agent, req.commit_sha, req.branch, req.ciphertext_b64, req.nonce_b64, now),
        )
        if row["lock_device_id"] == device["id"]:
            conn.execute("UPDATE projects SET updated_at = ?, lock_heartbeat_ts = ? WHERE slug = ?", (now, utc_ts(), slug))
        else:
            conn.execute("UPDATE projects SET updated_at = ? WHERE slug = ?", (now, slug))
        return {"ok": True, "id": cur.lastrowid, "created_at": now}


@app.post("/api/v1/projects/{slug}/claim")
def claim_project(slug: str, req: ClaimReq, device: dict[str, Any] = Depends(require_device)):
    require_role(device, {"full", "log_only"})
    now = utc_now()
    ts = utc_ts()
    with get_db() as conn:
        row = conn.execute("SELECT * FROM projects WHERE slug = ?", (slug,)).fetchone()
        if not row:
            raise HTTPException(status_code=404, detail="Project not found")
        if is_lock_active(row) and row["lock_device_id"] != device["id"] and not req.force:
            return JSONResponse(
                status_code=409,
                content={
                    "detail": f"Project is currently locked by {row['lock_device_name']} ({row['lock_agent']}). Pass force=true to take over.",
                    "lock": {
                        "device_id": row["lock_device_id"],
                        "device_name": row["lock_device_name"],
                        "agent": row["lock_agent"],
                        "since": row["lock_since"],
                        "heartbeat_ts": row["lock_heartbeat_ts"],
                    },
                },
            )
        conn.execute(
            """
            UPDATE projects
            SET lock_device_id = ?, lock_device_name = ?, lock_agent = ?, lock_since = ?, lock_heartbeat_ts = ?, updated_at = ?
            WHERE slug = ?
            """,
            (device["id"], device["name"], req.agent, now, ts, now, slug),
        )
        updated = conn.execute("SELECT * FROM projects WHERE slug = ?", (slug,)).fetchone()
        return {"ok": True, "project": format_project(updated, include_state=True)}


@app.post("/api/v1/projects/{slug}/heartbeat")
def heartbeat_project(slug: str, device: dict[str, Any] = Depends(require_device)):
    require_role(device, {"full", "log_only"})
    with get_db() as conn:
        row = conn.execute("SELECT * FROM projects WHERE slug = ?", (slug,)).fetchone()
        if not row:
            raise HTTPException(status_code=404, detail="Project not found")
        if row["lock_device_id"] != device["id"]:
            raise HTTPException(status_code=409, detail="You do not hold the lock for this project")
        conn.execute("UPDATE projects SET lock_heartbeat_ts = ? WHERE slug = ?", (utc_ts(), slug))
    return {"ok": True}


@app.post("/api/v1/projects/{slug}/release")
def release_project(slug: str, force: bool = False, device: dict[str, Any] = Depends(require_device)):
    require_role(device, {"full", "log_only"})
    with get_db() as conn:
        row = conn.execute("SELECT * FROM projects WHERE slug = ?", (slug,)).fetchone()
        if not row:
            raise HTTPException(status_code=404, detail="Project not found")
        if is_lock_active(row) and row["lock_device_id"] != device["id"] and not force:
            raise HTTPException(status_code=409, detail="Lock held by another device; pass force=true to release")
        conn.execute(
            """
            UPDATE projects
            SET lock_device_id = NULL, lock_device_name = NULL, lock_agent = NULL, lock_since = NULL, lock_heartbeat_ts = NULL
            WHERE slug = ?
            """,
            (slug,),
        )
    return {"ok": True}


@app.get("/api/v1/backup/export")
def backup_export(device: dict[str, Any] = Depends(require_device)):
    require_role(device, {"full"})
    tmp = Path(tempfile.mkdtemp()) / "relay-encrypted-backup.db"
    with get_db() as conn:
        dst = sqlite3.connect(str(tmp))
        conn.backup(dst)
        dst.close()
    return FileResponse(str(tmp), filename=f"relay-backup-{utc_ts()}.db", media_type="application/octet-stream")


@app.get("/", response_class=HTMLResponse)
def dashboard():
    index = STATIC_DIR / "index.html"
    if not index.exists():
        return HTMLResponse("<h1>AI Relay Hub</h1><p>Dashboard not built yet.</p>")
    return HTMLResponse(index.read_text(encoding="utf-8"))


if DL_DIR.exists():
    app.mount("/dl", StaticFiles(directory=str(DL_DIR)), name="downloads")
