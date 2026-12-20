package main

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const DefaultServerURL = "https://relay.example.com"
const DefaultSSHHost = "YOUR_SERVER_IP"

type VaultPayload struct {
	Version     int    `json:"version"`
	GitHubToken string `json:"github_token"`
	GitHubUser  string `json:"github_user"`
	LogKeyB64   string `json:"log_key_b64"`
	SSHHost     string `json:"ssh_host"`
	SSHUser     string `json:"ssh_user"`
	SSHPort     int    `json:"ssh_port"`
	BackupRepo  string `json:"backup_repo"`
}

type LocalConfig struct {
	Server      string `json:"server"`
	DeviceID    string `json:"device_id"`
	DeviceName  string `json:"device_name"`
	Role        string `json:"role"`
	DeviceToken string `json:"device_token"`
	LogKeyB64   string `json:"log_key_b64"`
	GitHubUser  string `json:"github_user"`
	GitHubToken string `json:"github_token"`
	SSHHost     string `json:"ssh_host"`
	SSHUser     string `json:"ssh_user"`
	SSHPort     int    `json:"ssh_port"`
	SSHKeyPath  string `json:"ssh_key_path"`
	BackupRepo  string `json:"backup_repo"`
}

type StateBody struct {
	Goal      string `json:"goal"`
	Done      string `json:"done"`
	NextSteps string `json:"next_steps"`
	Notes     string `json:"notes"`
}

type JournalBody struct {
	What    string `json:"what"`
	How     string `json:"how"`
	Outcome string `json:"outcome"`
}

type apiClient struct {
	baseURL string
	token   string
	http    *http.Client
}

func newAPI(baseURL, token string) *apiClient {
	return &apiClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		http:    newHTTPClient(),
	}
}

func (c *apiClient) doJSON(method, path string, in any, out any) (int, error) {
	var r io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return 0, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.baseURL+path, r)
	if err != nil {
		return 0, err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errObj struct {
			Detail string `json:"detail"`
		}
		if json.Unmarshal(data, &errObj) == nil && errObj.Detail != "" {
			return resp.StatusCode, fmt.Errorf("HTTP %d: %s", resp.StatusCode, errObj.Detail)
		}
		return resp.StatusCode, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return resp.StatusCode, err
		}
	}
	return resp.StatusCode, nil
}

func loadConfig() (*LocalConfig, []byte, error) {
	p := configPath()
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, nil, fmt.Errorf("not configured yet (%s). Run 'relay join' or 'relay init' first", p)
	}
	var cfg LocalConfig
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, nil, err
	}
	lk, err := base64.StdEncoding.DecodeString(cfg.LogKeyB64)
	if err != nil || len(lk) != 32 {
		return nil, nil, fmt.Errorf("invalid log_key in %s", p)
	}
	return &cfg, lk, nil
}

func saveConfig(cfg *LocalConfig) error {
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return writeSecretFile(configPath(), b)
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "Error: %v\n", err)
	os.Exit(1)
}

func usage() {
	fmt.Print(`AI Relay CLI - Cross-device encrypted AI handoff tool

Usage:
  relay init    [--server URL] [--ssh-host IP]     First-time vault setup (interactive)
  relay join    [--server URL] [--name DEVICE]     Onboard a new device (asks master passphrase once)
  relay status                                     List all projects and active locks
  relay new     <slug> --title "..." [--no-repo]   Create project (+ private GitHub repo)
  relay claim   <slug> [--agent AI] [--force] [--dir PATH]
                                                   Claim project lock, pull/clone code, show handoff
  relay show    <slug> [--limit 20] [--handoff]    Show decrypted state and journal
  relay log     <slug> --what "..." [--how "..."] [--outcome "..."] [--agent AI]
                                                   Append encrypted journal entry
  relay state   <slug> [--goal ..] [--done ..] [--next ..] [--notes ..] [--status active|paused|done]
                                                   Update encrypted state snapshot
  relay sync    <slug> --what "..." [--how ".."] [--outcome ".."] [--next ".."] [--message ".."] [--agent AI]
                                                   Git commit+push + log + optional state update
  relay watch   <slug> [--interval 300] [--agent AI]
                                                   Auto-commit & push WIP changes periodically
  relay release <slug> [--force]                   Release project lock
  relay ssh     [command...]                       SSH to relay-server using this device's key
  relay token   create --name "..." [--role log_only|readonly]
                                                   Create scoped token for Muse / DeepSeek / Web UI
  relay devices                                    List enrolled devices
  relay revoke  <device_id>                        Revoke device token and remove its SSH key
  relay backup                                     Export encrypted DB to private GitHub repo
  relay vault   update-github-token                Rotate GitHub token inside encrypted vault
`)
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}
	cmd := os.Args[1]
	args := os.Args[2:]
	switch cmd {
	case "init":
		cmdInit(args)
	case "join":
		cmdJoin(args)
	case "status", "ls":
		cmdStatus(args)
	case "new":
		cmdNew(args)
	case "claim":
		cmdClaim(args)
	case "show":
		cmdShow(args)
	case "log":
		cmdLog(args)
	case "state":
		cmdState(args)
	case "sync":
		cmdSync(args)
	case "watch":
		cmdWatch(args)
	case "release":
		cmdRelease(args)
	case "ssh":
		cmdSSH(args)
	case "token":
		cmdToken(args)
	case "devices":
		cmdDevices(args)
	case "revoke":
		cmdRevoke(args)
	case "backup":
		cmdBackup(args)
	case "vault":
		cmdVault(args)
	case "-h", "--help", "help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n\n", cmd)
		usage()
		os.Exit(1)
	}
}

func cmdInit(args []string) {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	server := fs.String("server", DefaultServerURL, "Relay Hub URL")
	sshHost := fs.String("ssh-host", DefaultSSHHost, "SSH host IP/domain")
	sshUser := fs.String("ssh-user", "relay", "SSH user")
	sshPort := fs.Int("ssh-port", 22, "SSH port")
	devName := fs.String("name", defaultDeviceName(), "Device name")
	_ = fs.Parse(args)

	api := newAPI(*server, "")
	var meta struct {
		Initialized bool `json:"initialized"`
	}
	if _, err := api.doJSON("GET", "/api/v1/vault/meta", nil, &meta); err != nil {
		fatal(fmt.Errorf("cannot reach Relay Hub at %s: %w", *server, err))
	}
	if meta.Initialized {
		fatal(fmt.Errorf("vault is already initialized on %s. Run 'relay join --server %s' instead", *server, *server))
	}

	p1, err := readHidden("Set Master Passphrase (will NOT be saved anywhere): ", "RELAY_PASSPHRASE")
	if err != nil || len(p1) < 8 {
		fatal(fmt.Errorf("master passphrase must be at least 8 characters"))
	}
	if os.Getenv("RELAY_PASSPHRASE") == "" {
		p2, err := readHidden("Confirm Master Passphrase: ", "")
		if err != nil || p1 != p2 {
			fatal(fmt.Errorf("passphrases do not match"))
		}
	}

	ghToken, err := readHidden("Enter GitHub Fine-grained Token (hidden): ", "RELAY_GITHUB_TOKEN")
	if err != nil || ghToken == "" {
		fatal(fmt.Errorf("GitHub token is required"))
	}

	fmt.Println("Verifying GitHub token...")
	ghUser, err := githubVerifyUser(api.http, ghToken)
	if err != nil {
		fatal(err)
	}
	fmt.Printf("GitHub authenticated as: %s\n", ghUser)

	saltBytes, err := randomBytes(32)
	if err != nil {
		fatal(err)
	}
	saltHex := hex.EncodeToString(saltBytes)
	logKeyBytes, err := randomBytes(32)
	if err != nil {
		fatal(err)
	}

	keys, err := deriveKeys(p1, saltHex, DefaultKDFIterations)
	if err != nil {
		fatal(err)
	}
	vault := VaultPayload{
		Version:     1,
		GitHubToken: ghToken,
		GitHubUser:  ghUser,
		LogKeyB64:   base64.StdEncoding.EncodeToString(logKeyBytes),
		SSHHost:     *sshHost,
		SSHUser:     *sshUser,
		SSHPort:     *sshPort,
		BackupRepo:  ghUser + "/relay-backup",
	}
	ctB64, nonceB64, err := encryptJSON(keys.VaultEncKey, vault)
	if err != nil {
		fatal(err)
	}

	initReq := map[string]any{
		"salt_hex":       saltHex,
		"kdf_iterations": DefaultKDFIterations,
		"auth_key_hex":   keys.AuthKeyHex,
		"ciphertext_b64": ctB64,
		"nonce_b64":      nonceB64,
	}
	if _, err := api.doJSON("POST", "/api/v1/vault/init", initReq, nil); err != nil {
		fatal(err)
	}
	fmt.Println("Encrypted vault initialized on server.")

	// Now enroll this machine automatically
	if err := enrollWithKeys(*server, *devName, keys); err != nil {
		fatal(err)
	}
}

func cmdJoin(args []string) {
	fs := flag.NewFlagSet("join", flag.ExitOnError)
	server := fs.String("server", DefaultServerURL, "Relay Hub URL")
	devName := fs.String("name", defaultDeviceName(), "Device name")
	_ = fs.Parse(args)

	api := newAPI(*server, "")
	var meta struct {
		Initialized   bool   `json:"initialized"`
		SaltHex       string `json:"salt_hex"`
		KDFIterations int    `json:"kdf_iterations"`
	}
	if _, err := api.doJSON("GET", "/api/v1/vault/meta", nil, &meta); err != nil {
		fatal(fmt.Errorf("cannot reach Relay Hub at %s: %w", *server, err))
	}
	if !meta.Initialized {
		fatal(fmt.Errorf("vault is not initialized yet. Run 'relay init --server %s' first", *server))
	}

	pass, err := readHidden("Enter Master Passphrase: ", "RELAY_PASSPHRASE")
	if err != nil || pass == "" {
		fatal(fmt.Errorf("passphrase required"))
	}
	keys, err := deriveKeys(pass, meta.SaltHex, meta.KDFIterations)
	if err != nil {
		fatal(err)
	}
	if err := enrollWithKeys(*server, *devName, keys); err != nil {
		fatal(err)
	}
}

func enrollWithKeys(server, devName string, keys *DerivedKeys) error {
	privPath, pubKey, err := ensureSSHKey(devName)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not generate SSH key (%v). Continuing without SSH.\n", err)
		pubKey = ""
	}

	api := newAPI(server, "")
	req := map[string]any{
		"auth_key_hex": keys.AuthKeyHex,
		"device_name":  devName,
		"os":           detectOSLabel(),
		"role":         "full",
		"ssh_pubkey":   pubKey,
	}
	var resp struct {
		DeviceID    string `json:"device_id"`
		DeviceName  string `json:"device_name"`
		Role        string `json:"role"`
		DeviceToken string `json:"device_token"`
		Vault       struct {
			CiphertextB64 string `json:"ciphertext_b64"`
			NonceB64      string `json:"nonce_b64"`
		} `json:"vault"`
	}
	if _, err := api.doJSON("POST", "/api/v1/enroll", req, &resp); err != nil {
		return err
	}

	var vault VaultPayload
	if err := decryptJSON(keys.VaultEncKey, resp.Vault.CiphertextB64, resp.Vault.NonceB64, &vault); err != nil {
		return err
	}

	cfg := &LocalConfig{
		Server:      strings.TrimRight(server, "/"),
		DeviceID:    resp.DeviceID,
		DeviceName:  resp.DeviceName,
		Role:        resp.Role,
		DeviceToken: resp.DeviceToken,
		LogKeyB64:   vault.LogKeyB64,
		GitHubUser:  vault.GitHubUser,
		GitHubToken: vault.GitHubToken,
		SSHHost:     vault.SSHHost,
		SSHUser:     vault.SSHUser,
		SSHPort:     vault.SSHPort,
		SSHKeyPath:  privPath,
		BackupRepo:  vault.BackupRepo,
	}
	if err := saveConfig(cfg); err != nil {
		return err
	}
	if err := configureGitCredentials(cfg.GitHubUser, cfg.GitHubToken); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: git credential setup failed: %v\n", err)
	}
	if privPath != "" && cfg.SSHHost != "" {
		if err := ensureSSHConfig(cfg.SSHHost, cfg.SSHUser, cfg.SSHPort, privPath); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: ssh config setup failed: %v\n", err)
		}
	}

	fmt.Printf("\nDevice enrolled successfully!\n")
	fmt.Printf("  Device ID : %s (%s)\n", cfg.DeviceID, cfg.DeviceName)
	fmt.Printf("  Config    : %s (user-only permissions)\n", configPath())
	fmt.Printf("  GitHub    : %s (configured in ~/.git-credentials)\n", cfg.GitHubUser)
	if cfg.SSHHost != "" && privPath != "" {
		fmt.Printf("  SSH       : ssh relay-server (%s@%s)\n", cfg.SSHUser, cfg.SSHHost)
	}
	fmt.Printf("\nRun 'relay status' to see all active projects.\n")
	return nil
}

func cmdStatus(args []string) {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	all := fs.Bool("all", false, "Include archived projects")
	jsonOut := fs.Bool("json", false, "Output JSON")
	_ = fs.Parse(args)

	cfg, _, err := loadConfig()
	if err != nil {
		fatal(err)
	}
	api := newAPI(cfg.Server, cfg.DeviceToken)
	path := "/api/v1/projects"
	if *all {
		path += "?include_archived=true"
	}
	var resp struct {
		Projects []struct {
			Slug         string `json:"slug"`
			Title        string `json:"title"`
			Status       string `json:"status"`
			RepoURL      string `json:"repo_url"`
			JournalCount int    `json:"journal_count"`
			UpdatedAt    string `json:"updated_at"`
			Lock         *struct {
				DeviceName string `json:"device_name"`
				Agent      string `json:"agent"`
				Since      string `json:"since"`
			} `json:"lock"`
		} `json:"projects"`
	}
	if _, err := api.doJSON("GET", path, nil, &resp); err != nil {
		fatal(err)
	}
	if *jsonOut {
		b, _ := json.MarshalIndent(resp, "", "  ")
		fmt.Println(string(b))
		return
	}
	fmt.Printf("Relay Hub: %s  |  Device: %s (%s)\n\n", cfg.Server, cfg.DeviceName, cfg.DeviceID)
	if len(resp.Projects) == 0 {
		fmt.Println("No projects yet. Create one with: relay new <slug> --title \"Project Title\"")
		return
	}
	for _, p := range resp.Projects {
		lockStr := "unlocked"
		if p.Lock != nil {
			lockStr = fmt.Sprintf("LOCKED by %s (%s)", p.Lock.DeviceName, p.Lock.Agent)
		}
		fmt.Printf("- %-22s [%s] %s (%d logs, %s)\n", p.Slug, p.Status, p.Title, p.JournalCount, lockStr)
		if p.RepoURL != "" {
			fmt.Printf("    repo: %s  |  updated: %s\n", p.RepoURL, p.UpdatedAt)
		} else {
			fmt.Printf("    updated: %s\n", p.UpdatedAt)
		}
	}
}

func cmdNew(args []string) {
	if len(args) < 1 {
		fatal(fmt.Errorf("usage: relay new <slug> --title \"...\" [--repo URL] [--no-repo] [--dir .]"))
	}
	slug := strings.ToLower(strings.TrimSpace(args[0]))
	fs := flag.NewFlagSet("new", flag.ExitOnError)
	title := fs.String("title", slug, "Project display title")
	repoURL := fs.String("repo", "", "Existing GitHub repo URL")
	noRepo := fs.Bool("no-repo", false, "Do not auto-create a private GitHub repo")
	dir := fs.String("dir", "", "Local directory to git-init and bind to remote")
	goal := fs.String("goal", "", "Initial project goal")
	_ = fs.Parse(args[1:])

	cfg, logKey, err := loadConfig()
	if err != nil {
		fatal(err)
	}
	api := newAPI(cfg.Server, cfg.DeviceToken)

	finalRepo := *repoURL
	defaultBranch := "main"
	if finalRepo == "" && !*noRepo && cfg.GitHubToken != "" && cfg.GitHubUser != "" {
		fmt.Printf("Creating private GitHub repo %s/%s...\n", cfg.GitHubUser, slug)
		r, err := githubEnsurePrivateRepo(api.http, cfg.GitHubToken, cfg.GitHubUser, slug, *title)
		if err != nil {
			fatal(err)
		}
		finalRepo = r.HTMLURL
		if r.DefaultBranch != "" {
			defaultBranch = r.DefaultBranch
		}
		fmt.Printf("Private repo ready: %s\n", finalRepo)
	}

	req := map[string]any{
		"slug":           slug,
		"title":          *title,
		"repo_url":       finalRepo,
		"default_branch": defaultBranch,
	}
	if _, err := api.doJSON("POST", "/api/v1/projects", req, nil); err != nil {
		fatal(err)
	}
	if *goal != "" {
		ct, nonce, err := encryptJSON(logKey, StateBody{Goal: *goal})
		if err == nil {
			_, _ = api.doJSON("PUT", "/api/v1/projects/"+url.PathEscape(slug)+"/state", map[string]any{
				"ciphertext_b64": ct,
				"nonce_b64":      nonce,
			}, nil)
		}
	}

	if *dir != "" && finalRepo != "" {
		if _, err := exec.LookPath("git"); err == nil {
			if _, err := os.Stat(filepath.Join(*dir, ".git")); os.IsNotExist(err) {
				_, _ = runGit(*dir, "init", "-b", defaultBranch)
			}
			cloneURL := finalRepo
			if !strings.HasSuffix(cloneURL, ".git") {
				cloneURL += ".git"
			}
			_, _ = runGit(*dir, "remote", "remove", "origin")
			_, _ = runGit(*dir, "remote", "add", "origin", cloneURL)
			fmt.Printf("Bound local dir %s -> %s\n", *dir, cloneURL)
		}
	}

	fmt.Printf("Project '%s' created.\n", slug)
}

type projectDetailResp struct {
	Project struct {
		Slug          string `json:"slug"`
		Title         string `json:"title"`
		Status        string `json:"status"`
		RepoURL       string `json:"repo_url"`
		DefaultBranch string `json:"default_branch"`
		UpdatedAt     string `json:"updated_at"`
		Lock          *struct {
			DeviceID   string `json:"device_id"`
			DeviceName string `json:"device_name"`
			Agent      string `json:"agent"`
			Since      string `json:"since"`
		} `json:"lock"`
		State *struct {
			CiphertextB64 string `json:"ciphertext_b64"`
			NonceB64      string `json:"nonce_b64"`
			UpdatedAt     string `json:"updated_at"`
		} `json:"state"`
	} `json:"project"`
	Journal []struct {
		ID            int    `json:"id"`
		DeviceName    string `json:"device_name"`
		Agent         string `json:"agent"`
		CommitSHA     string `json:"commit_sha"`
		Branch        string `json:"branch"`
		CiphertextB64 string `json:"ciphertext_b64"`
		NonceB64      string `json:"nonce_b64"`
		CreatedAt     string `json:"created_at"`
	} `json:"journal"`
}

func fetchAndPrintProject(cfg *LocalConfig, logKey []byte, slug string, limit int, handoff bool) *projectDetailResp {
	api := newAPI(cfg.Server, cfg.DeviceToken)
	var det projectDetailResp
	path := fmt.Sprintf("/api/v1/projects/%s?limit=%d", url.PathEscape(slug), limit)
	if _, err := api.doJSON("GET", path, nil, &det); err != nil {
		fatal(err)
	}
	var st StateBody
	if det.Project.State != nil && det.Project.State.CiphertextB64 != "" {
		if err := decryptJSON(logKey, det.Project.State.CiphertextB64, det.Project.State.NonceB64, &st); err != nil {
			st.Notes = "(state decryption failed)"
		}
	}

	if handoff {
		fmt.Printf("# 项目接力上下文：%s (%s)\n", det.Project.Title, det.Project.Slug)
		fmt.Printf("GitHub 仓库：%s（分支：%s）\n当前状态：%s\n\n", det.Project.RepoURL, det.Project.DefaultBranch, det.Project.Status)
		fmt.Printf("## 目标\n%s\n\n## 已完成\n%s\n\n## 下一步具体怎么做\n%s\n\n## 卡点 / 决策 / 注意事项\n%s\n\n## 最近工作流水\n",
			emptyDash(st.Goal), emptyDash(st.Done), emptyDash(st.NextSteps), emptyDash(st.Notes))
	} else {
		fmt.Printf("=== %s (%s) [%s] ===\n", det.Project.Title, det.Project.Slug, det.Project.Status)
		if det.Project.RepoURL != "" {
			fmt.Printf("Repo   : %s (branch: %s)\n", det.Project.RepoURL, det.Project.DefaultBranch)
		}
		if det.Project.Lock != nil {
			fmt.Printf("Lock   : %s (%s) since %s\n", det.Project.Lock.DeviceName, det.Project.Lock.Agent, det.Project.Lock.Since)
		} else {
			fmt.Printf("Lock   : unlocked\n")
		}
		fmt.Printf("\n--- STATE ---\nGoal      : %s\nDone      : %s\nNext Steps: %s\nNotes     : %s\n\n--- JOURNAL (last %d) ---\n",
			emptyDash(st.Goal), emptyDash(st.Done), emptyDash(st.NextSteps), emptyDash(st.Notes), len(det.Journal))
	}

	if len(det.Journal) == 0 {
		fmt.Println("(no journal entries yet)")
	}
	for _, j := range det.Journal {
		var jb JournalBody
		if err := decryptJSON(logKey, j.CiphertextB64, j.NonceB64, &jb); err != nil {
			jb.What = "(decryption failed)"
		}
		commitPart := ""
		if j.CommitSHA != "" {
			commitPart = " @ " + j.CommitSHA
		}
		fmt.Printf("- [%s] (%s / %s%s)\n", j.CreatedAt, j.DeviceName, j.Agent, commitPart)
		fmt.Printf("  What   : %s\n", jb.What)
		if jb.How != "" {
			fmt.Printf("  How    : %s\n", jb.How)
		}
		if jb.Outcome != "" {
			fmt.Printf("  Outcome: %s\n", jb.Outcome)
		}
	}
	return &det
}

func emptyDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func cmdShow(args []string) {
	if len(args) < 1 {
		fatal(fmt.Errorf("usage: relay show <slug> [--limit 20] [--handoff]"))
	}
	slug := args[0]
	fs := flag.NewFlagSet("show", flag.ExitOnError)
	limit := fs.Int("limit", 20, "Number of journal entries")
	handoff := fs.Bool("handoff", false, "Print markdown handoff briefing")
	_ = fs.Parse(args[1:])

	cfg, logKey, err := loadConfig()
	if err != nil {
		fatal(err)
	}
	fetchAndPrintProject(cfg, logKey, slug, *limit, *handoff)
}

func cmdClaim(args []string) {
	if len(args) < 1 {
		fatal(fmt.Errorf("usage: relay claim <slug> [--agent AI] [--force] [--dir PATH]"))
	}
	slug := args[0]
	fs := flag.NewFlagSet("claim", flag.ExitOnError)
	agent := fs.String("agent", "AI", "AI agent name")
	force := fs.Bool("force", false, "Force takeover if locked by another device")
	dir := fs.String("dir", "", "Directory to clone or git pull the repository")
	_ = fs.Parse(args[1:])

	cfg, logKey, err := loadConfig()
	if err != nil {
		fatal(err)
	}
	api := newAPI(cfg.Server, cfg.DeviceToken)
	if _, err := api.doJSON("POST", "/api/v1/projects/"+url.PathEscape(slug)+"/claim", map[string]any{
		"agent": *agent,
		"force": *force,
	}, nil); err != nil {
		fatal(err)
	}
	fmt.Printf("Claimed lock on '%s' as %s (%s).\n\n", slug, cfg.DeviceName, *agent)
	det := fetchAndPrintProject(cfg, logKey, slug, 15, false)

	if *dir != "" && det.Project.RepoURL != "" {
		if _, err := exec.LookPath("git"); err == nil {
			cloneURL := det.Project.RepoURL
			if !strings.HasSuffix(cloneURL, ".git") {
				cloneURL += ".git"
			}
			if _, err := os.Stat(filepath.Join(*dir, ".git")); os.IsNotExist(err) {
				fmt.Printf("\nCloning %s into %s...\n", cloneURL, *dir)
				out, err := runGit("", "clone", cloneURL, *dir)
				if err != nil {
					fmt.Fprintf(os.Stderr, "git clone warning: %v (%s)\n", err, out)
				}
			} else {
				fmt.Printf("\nPulling latest changes in %s...\n", *dir)
				out, err := runGit(*dir, "pull", "--rebase", "--autostash")
				if err != nil {
					fmt.Fprintf(os.Stderr, "git pull warning: %v (%s)\n", err, out)
				}
			}
		}
	}
}

func cmdLog(args []string) {
	if len(args) < 1 {
		fatal(fmt.Errorf("usage: relay log <slug> --what \"...\" [--how \"...\"] [--outcome \"...\"] [--agent AI] [--dir .]"))
	}
	slug := args[0]
	fs := flag.NewFlagSet("log", flag.ExitOnError)
	what := fs.String("what", "", "What was done (required)")
	how := fs.String("how", "", "How it was done")
	outcome := fs.String("outcome", "", "Outcome / deliverables")
	agent := fs.String("agent", "AI", "AI agent name")
	commit := fs.String("commit", "auto", "Git commit SHA (or 'auto')")
	branch := fs.String("branch", "auto", "Git branch (or 'auto')")
	dir := fs.String("dir", ".", "Git repo directory for auto-detecting commit/branch")
	_ = fs.Parse(args[1:])

	if strings.TrimSpace(*what) == "" {
		fatal(fmt.Errorf("--what is required"))
	}

	cfg, logKey, err := loadConfig()
	if err != nil {
		fatal(err)
	}
	bVal, cVal := *branch, *commit
	if bVal == "auto" || cVal == "auto" {
		db, dc := detectGitHead(*dir)
		if bVal == "auto" {
			bVal = db
		}
		if cVal == "auto" {
			cVal = dc
		}
	}
	ct, nonce, err := encryptJSON(logKey, JournalBody{
		What:    *what,
		How:     *how,
		Outcome: *outcome,
	})
	if err != nil {
		fatal(err)
	}
	api := newAPI(cfg.Server, cfg.DeviceToken)
	var resp struct {
		ID        int    `json:"id"`
		CreatedAt string `json:"created_at"`
	}
	if _, err := api.doJSON("POST", "/api/v1/projects/"+url.PathEscape(slug)+"/journal", map[string]any{
		"agent":          *agent,
		"commit_sha":     cVal,
		"branch":         bVal,
		"ciphertext_b64": ct,
		"nonce_b64":      nonce,
	}, &resp); err != nil {
		fatal(err)
	}
	fmt.Printf("Logged encrypted entry #%d for '%s' at %s.\n", resp.ID, slug, resp.CreatedAt)
}

func cmdState(args []string) {
	if len(args) < 1 {
		fatal(fmt.Errorf("usage: relay state <slug> [--goal ..] [--done ..] [--next ..] [--notes ..] [--status active|paused|done]"))
	}
	slug := args[0]
	fs := flag.NewFlagSet("state", flag.ExitOnError)
	goal := fs.String("goal", "", "Project goal")
	done := fs.String("done", "", "Completed items")
	nextSteps := fs.String("next", "", "Concrete next steps")
	notes := fs.String("notes", "", "Blockers, decisions, notes")
	status := fs.String("status", "", "Project status: active|paused|done|archived")
	repoURL := fs.String("repo", "", "Update repo URL")
	replace := fs.Bool("replace", false, "Overwrite all fields instead of merging with existing state")
	_ = fs.Parse(args[1:])

	cfg, logKey, err := loadConfig()
	if err != nil {
		fatal(err)
	}
	api := newAPI(cfg.Server, cfg.DeviceToken)

	var st StateBody
	if !*replace {
		var det projectDetailResp
		if _, err := api.doJSON("GET", "/api/v1/projects/"+url.PathEscape(slug)+"?limit=1", nil, &det); err != nil {
			fatal(err)
		}
		if det.Project.State != nil && det.Project.State.CiphertextB64 != "" {
			_ = decryptJSON(logKey, det.Project.State.CiphertextB64, det.Project.State.NonceB64, &st)
		}
	}
	if *goal != "" {
		st.Goal = *goal
	}
	if *done != "" {
		st.Done = *done
	}
	if *nextSteps != "" {
		st.NextSteps = *nextSteps
	}
	if *notes != "" {
		st.Notes = *notes
	}

	ct, nonce, err := encryptJSON(logKey, st)
	if err != nil {
		fatal(err)
	}
	req := map[string]any{
		"ciphertext_b64": ct,
		"nonce_b64":      nonce,
	}
	if *status != "" {
		req["status"] = *status
	}
	if *repoURL != "" {
		req["repo_url"] = *repoURL
	}
	if _, err := api.doJSON("PUT", "/api/v1/projects/"+url.PathEscape(slug)+"/state", req, nil); err != nil {
		fatal(err)
	}
	fmt.Printf("Encrypted state snapshot updated for '%s'.\n", slug)
}

func cmdSync(args []string) {
	if len(args) < 1 {
		fatal(fmt.Errorf("usage: relay sync <slug> --what \"...\" [--how \"...\"] [--outcome \"...\"] [--next \"...\"] [--done \"...\"] [--notes \"...\"] [--message \"...\"] [--agent AI] [--dir .]"))
	}
	slug := args[0]
	fs := flag.NewFlagSet("sync", flag.ExitOnError)
	what := fs.String("what", "", "What was done")
	how := fs.String("how", "", "How it was done")
	outcome := fs.String("outcome", "", "Outcome")
	nextSteps := fs.String("next", "", "Updated next steps")
	done := fs.String("done", "", "Updated completed summary")
	notes := fs.String("notes", "", "Updated notes/blockers")
	status := fs.String("status", "", "Project status")
	msg := fs.String("message", "", "Git commit message (defaults to --what)")
	agent := fs.String("agent", "AI", "AI agent name")
	dir := fs.String("dir", ".", "Git repo directory")
	noGit := fs.Bool("no-git", false, "Skip git commit/push")
	_ = fs.Parse(args[1:])

	if !*noGit {
		if _, err := exec.LookPath("git"); err == nil {
			if _, err := os.Stat(filepath.Join(*dir, ".git")); err == nil {
				stOut, _ := runGit(*dir, "status", "--porcelain")
				if stOut != "" {
					commitMsg := *msg
					if commitMsg == "" {
						commitMsg = *what
					}
					if commitMsg == "" {
						commitMsg = "wip: relay sync " + time.Now().Format("2006-01-02 15:04")
					}
					_, _ = runGit(*dir, "add", "-A")
					if out, err := runGit(*dir, "commit", "-m", commitMsg); err != nil {
						fmt.Fprintf(os.Stderr, "git commit note: %s\n", out)
					} else {
						fmt.Println("Git committed.")
					}
				}
				branch, _ := detectGitHead(*dir)
				if branch != "" {
					if out, err := runGit(*dir, "push", "-u", "origin", branch); err != nil {
						fmt.Fprintf(os.Stderr, "git push warning: %v (%s)\n", err, out)
					} else {
						fmt.Printf("Git pushed to origin/%s.\n", branch)
					}
				}
			}
		}
	}

	if *what != "" {
		logArgs := []string{slug, "--what", *what, "--how", *how, "--outcome", *outcome, "--agent", *agent, "--dir", *dir}
		cmdLog(logArgs)
	}
	if *nextSteps != "" || *done != "" || *notes != "" || *status != "" {
		stArgs := []string{slug}
		if *nextSteps != "" {
			stArgs = append(stArgs, "--next", *nextSteps)
		}
		if *done != "" {
			stArgs = append(stArgs, "--done", *done)
		}
		if *notes != "" {
			stArgs = append(stArgs, "--notes", *notes)
		}
		if *status != "" {
			stArgs = append(stArgs, "--status", *status)
		}
		cmdState(stArgs)
	}
}

func cmdWatch(args []string) {
	if len(args) < 1 {
		fatal(fmt.Errorf("usage: relay watch <slug> [--interval 300] [--agent AI] [--dir .]"))
	}
	slug := args[0]
	fs := flag.NewFlagSet("watch", flag.ExitOnError)
	interval := fs.Int("interval", 300, "Sync interval in seconds")
	agent := fs.String("agent", "relay-watch", "Agent name")
	dir := fs.String("dir", ".", "Git repo directory")
	_ = fs.Parse(args[1:])

	cfg, _, err := loadConfig()
	if err != nil {
		fatal(err)
	}
	api := newAPI(cfg.Server, cfg.DeviceToken)
	fmt.Printf("Watching '%s' in %s every %ds (Ctrl+C to stop)...\n", slug, *dir, *interval)
	ticker := time.NewTicker(time.Duration(*interval) * time.Second)
	defer ticker.Stop()

	for range ticker.C {
		_, _ = api.doJSON("POST", "/api/v1/projects/"+url.PathEscape(slug)+"/heartbeat", nil, nil)
		stOut, err := runGit(*dir, "status", "--porcelain")
		if err != nil || stOut == "" {
			continue
		}
		fmt.Printf("[%s] Changes detected, auto-syncing...\n", time.Now().Format("15:04:05"))
		cmdSync([]string{
			slug,
			"--dir", *dir,
			"--agent", *agent,
			"--what", "Auto-WIP checkpoint from " + cfg.DeviceName,
			"--how", "relay watch detected local file changes and pushed automatically",
			"--outcome", "Code pushed to remote",
		})
	}
}

func cmdRelease(args []string) {
	if len(args) < 1 {
		fatal(fmt.Errorf("usage: relay release <slug> [--force]"))
	}
	slug := args[0]
	fs := flag.NewFlagSet("release", flag.ExitOnError)
	force := fs.Bool("force", false, "Force release even if held by another device")
	_ = fs.Parse(args[1:])

	cfg, _, err := loadConfig()
	if err != nil {
		fatal(err)
	}
	api := newAPI(cfg.Server, cfg.DeviceToken)
	path := "/api/v1/projects/" + url.PathEscape(slug) + "/release"
	if *force {
		path += "?force=true"
	}
	if _, err := api.doJSON("POST", path, nil, nil); err != nil {
		fatal(err)
	}
	fmt.Printf("Released lock on '%s'.\n", slug)
}

func cmdSSH(args []string) {
	cfg, _, err := loadConfig()
	if err != nil {
		fatal(err)
	}
	if cfg.SSHHost == "" {
		fatal(fmt.Errorf("no SSH host configured"))
	}
	sshArgs := []string{
		"-i", cfg.SSHKeyPath,
		"-p", fmt.Sprintf("%d", cfg.SSHPort),
		"-o", "StrictHostKeyChecking=accept-new",
		fmt.Sprintf("%s@%s", cfg.SSHUser, cfg.SSHHost),
	}
	sshArgs = append(sshArgs, args...)
	cmd := exec.Command("ssh", sshArgs...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		os.Exit(1)
	}
}

func cmdToken(args []string) {
	if len(args) < 1 || args[0] != "create" {
		fatal(fmt.Errorf("usage: relay token create --name \"muse-web\" [--role log_only|readonly]"))
	}
	fs := flag.NewFlagSet("token create", flag.ExitOnError)
	name := fs.String("name", "web-agent", "Token label")
	role := fs.String("role", "log_only", "Role: log_only | readonly")
	_ = fs.Parse(args[1:])

	cfg, _, err := loadConfig()
	if err != nil {
		fatal(err)
	}
	api := newAPI(cfg.Server, cfg.DeviceToken)
	var resp struct {
		DeviceID    string `json:"device_id"`
		DeviceName  string `json:"device_name"`
		Role        string `json:"role"`
		DeviceToken string `json:"device_token"`
	}
	if _, err := api.doJSON("POST", "/api/v1/devices/create-scoped", map[string]any{
		"device_name": *name,
		"role":        *role,
	}, &resp); err != nil {
		fatal(err)
	}

	bundleJSON, _ := json.Marshal(map[string]string{
		"token":   resp.DeviceToken,
		"log_key": cfg.LogKeyB64,
	})
	bundle := "relay-access://" + base64.StdEncoding.EncodeToString(bundleJSON)

	fmt.Printf("Scoped %s token created (NO GitHub token, NO SSH access):\n\n", resp.Role)
	fmt.Printf("  Device ID   : %s\n", resp.DeviceID)
	fmt.Printf("  Device Token: %s\n", resp.DeviceToken)
	fmt.Printf("  Log Key     : %s\n", cfg.LogKeyB64)
	fmt.Printf("  Quick Bundle: %s\n", bundle)
	fmt.Printf("\nWeb Dashboard One-Click URL (fragment stays in browser, never sent to server):\n")
	fmt.Printf("  %s/#%s\n", cfg.Server, bundle)
	fmt.Printf("\nRevoke anytime with: relay revoke %s\n", resp.DeviceID)
}

func cmdDevices(args []string) {
	cfg, _, err := loadConfig()
	if err != nil {
		fatal(err)
	}
	api := newAPI(cfg.Server, cfg.DeviceToken)
	var resp struct {
		Devices []struct {
			ID        string  `json:"id"`
			Name      string  `json:"name"`
			OS        string  `json:"os"`
			Role      string  `json:"role"`
			HasSSH    int     `json:"has_ssh"`
			CreatedAt string  `json:"created_at"`
			LastSeen  string  `json:"last_seen"`
			RevokedAt *string `json:"revoked_at"`
		} `json:"devices"`
	}
	if _, err := api.doJSON("GET", "/api/v1/devices", nil, &resp); err != nil {
		fatal(err)
	}
	for _, d := range resp.Devices {
		st := "active"
		if d.RevokedAt != nil {
			st = "REVOKED"
		}
		sshFlag := ""
		if d.HasSSH != 0 {
			sshFlag = " +SSH"
		}
		fmt.Printf("- %-18s %-20s [%s%s] (%s) %s  last_seen=%s\n", d.ID, d.Name, d.Role, sshFlag, d.OS, st, d.LastSeen)
	}
}

func cmdRevoke(args []string) {
	if len(args) < 1 {
		fatal(fmt.Errorf("usage: relay revoke <device_id>"))
	}
	cfg, _, err := loadConfig()
	if err != nil {
		fatal(err)
	}
	api := newAPI(cfg.Server, cfg.DeviceToken)
	if _, err := api.doJSON("POST", "/api/v1/devices/"+url.PathEscape(args[0])+"/revoke", nil, nil); err != nil {
		fatal(err)
	}
	fmt.Printf("Revoked device %s (token invalidated and SSH key removed).\n", args[0])
}

func cmdBackup(args []string) {
	cfg, _, err := loadConfig()
	if err != nil {
		fatal(err)
	}
	if cfg.GitHubToken == "" || cfg.GitHubUser == "" {
		fatal(fmt.Errorf("GitHub credentials not available on this device"))
	}
	api := newAPI(cfg.Server, cfg.DeviceToken)

	req, err := http.NewRequest("GET", cfg.Server+"/api/v1/backup/export", nil)
	if err != nil {
		fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+cfg.DeviceToken)
	resp, err := api.http.Do(req)
	if err != nil {
		fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		fatal(fmt.Errorf("backup export failed: HTTP %d", resp.StatusCode))
	}
	dbBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		fatal(err)
	}

	repoName := "relay-backup"
	if parts := strings.Split(cfg.BackupRepo, "/"); len(parts) == 2 && parts[1] != "" {
		repoName = parts[1]
	}
	fmt.Printf("Ensuring private GitHub backup repo %s/%s...\n", cfg.GitHubUser, repoName)
	if _, err := githubEnsurePrivateRepo(api.http, cfg.GitHubToken, cfg.GitHubUser, repoName, "Encrypted AI Relay Hub backups"); err != nil {
		fatal(err)
	}
	msg := fmt.Sprintf("backup: encrypted relay.db (%s)", time.Now().UTC().Format(time.RFC3339))
	if err := githubPutFile(api.http, cfg.GitHubToken, cfg.GitHubUser, repoName, "relay-latest.db", msg, dbBytes); err != nil {
		fatal(err)
	}
	fmt.Printf("Encrypted backup (%d bytes) uploaded to private repo %s/%s.\n", len(dbBytes), cfg.GitHubUser, repoName)
}

func cmdVault(args []string) {
	if len(args) < 1 || args[0] != "update-github-token" {
		fatal(fmt.Errorf("usage: relay vault update-github-token"))
	}
	cfg, _, err := loadConfig()
	if err != nil {
		fatal(err)
	}
	api := newAPI(cfg.Server, "")
	var meta struct {
		SaltHex       string `json:"salt_hex"`
		KDFIterations int    `json:"kdf_iterations"`
	}
	if _, err := api.doJSON("GET", "/api/v1/vault/meta", nil, &meta); err != nil {
		fatal(err)
	}
	pass, err := readHidden("Enter Master Passphrase: ", "RELAY_PASSPHRASE")
	if err != nil || pass == "" {
		fatal(fmt.Errorf("passphrase required"))
	}
	keys, err := deriveKeys(pass, meta.SaltHex, meta.KDFIterations)
	if err != nil {
		fatal(err)
	}
	newToken, err := readHidden("Enter NEW GitHub Token: ", "RELAY_GITHUB_TOKEN")
	if err != nil || newToken == "" {
		fatal(fmt.Errorf("GitHub token required"))
	}
	ghUser, err := githubVerifyUser(api.http, newToken)
	if err != nil {
		fatal(err)
	}
	vault := VaultPayload{
		Version:     1,
		GitHubToken: newToken,
		GitHubUser:  ghUser,
		LogKeyB64:   cfg.LogKeyB64,
		SSHHost:     cfg.SSHHost,
		SSHUser:     cfg.SSHUser,
		SSHPort:     cfg.SSHPort,
		BackupRepo:  cfg.BackupRepo,
	}
	ct, nonce, err := encryptJSON(keys.VaultEncKey, vault)
	if err != nil {
		fatal(err)
	}
	if _, err := api.doJSON("PUT", "/api/v1/vault", map[string]any{
		"auth_key_hex":   keys.AuthKeyHex,
		"ciphertext_b64": ct,
		"nonce_b64":      nonce,
	}, nil); err != nil {
		fatal(err)
	}
	cfg.GitHubToken = newToken
	cfg.GitHubUser = ghUser
	_ = saveConfig(cfg)
	_ = configureGitCredentials(ghUser, newToken)
	fmt.Printf("Vault updated with new GitHub token for %s.\n", ghUser)
}
