package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func newHTTPClient() *http.Client {
	dialer := &net.Dialer{
		Timeout:   20 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	// On Android Termux, /etc/resolv.conf does not exist for static linux/arm64 binaries.
	if runtime.GOOS == "linux" {
		if _, err := os.Stat("/etc/resolv.conf"); errors.Is(err, os.ErrNotExist) {
			dialer.Resolver = &net.Resolver{
				PreferGo: true,
				Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
					d := net.Dialer{Timeout: 5 * time.Second}
					conn, err := d.DialContext(ctx, "udp", "1.1.1.1:53")
					if err != nil {
						return d.DialContext(ctx, "udp", "8.8.8.8:53")
					}
					return conn, nil
				},
			}
		}
	}
	return &http.Client{
		Timeout: 45 * time.Second,
		Transport: &http.Transport{
			DialContext:           dialer.DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          10,
			IdleConnTimeout:       60 * time.Second,
			TLSHandshakeTimeout:   15 * time.Second,
			ExpectContinueTimeout: 2 * time.Second,
		},
	}
}

func homeDir() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return h
}

func configPath() string {
	if p := os.Getenv("RELAY_CONFIG"); p != "" {
		return p
	}
	return filepath.Join(homeDir(), ".relay", "config.json")
}

// restrictFilePerms restricts a sensitive file so only the current user can read/write it.
func restrictFilePerms(path string) error {
	if runtime.GOOS == "windows" {
		user := os.Getenv("USERNAME")
		if user == "" {
			return nil
		}
		// Remove inherited permissions and grant only current user Full Control
		cmd := exec.Command("icacls", path, "/inheritance:r", "/grant:r", user+":(F)")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("icacls failed: %v (%s)", err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	return os.Chmod(path, 0600)
}

func writeSecretFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		return err
	}
	return restrictFilePerms(path)
}

func readHidden(prompt string, envFallback string) (string, error) {
	if envFallback != "" {
		if v := os.Getenv(envFallback); v != "" {
			return strings.TrimSpace(v), nil
		}
	}
	fmt.Fprint(os.Stderr, prompt)
	if runtime.GOOS == "windows" {
		ps := `$s = Read-Host -AsSecureString; $b = [Runtime.InteropServices.Marshal]::SecureStringToBSTR($s); try { [Runtime.InteropServices.Marshal]::PtrToStringAuto($b) } finally { [Runtime.InteropServices.Marshal]::ZeroFreeBSTR($b) }`
		cmd := exec.Command("powershell", "-NoProfile", "-Command", ps)
		cmd.Stdin = os.Stdin
		cmd.Stderr = os.Stderr
		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("failed to read hidden input: %w", err)
		}
		return strings.TrimSpace(string(out)), nil
	}

	// Unix/macOS/Termux: disable echo via stty
	sttyOff := exec.Command("stty", "-echo")
	sttyOff.Stdin = os.Stdin
	_ = sttyOff.Run()
	defer func() {
		sttyOn := exec.Command("stty", "echo")
		sttyOn.Stdin = os.Stdin
		_ = sttyOn.Run()
		fmt.Fprintln(os.Stderr)
	}()

	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func ensureSSHKey(deviceName string) (privPath string, pubKey string, err error) {
	sshDir := filepath.Join(homeDir(), ".ssh")
	if err := os.MkdirAll(sshDir, 0700); err != nil {
		return "", "", err
	}
	privPath = filepath.Join(sshDir, "relay_ed25519")
	pubPath := privPath + ".pub"
	if _, err := os.Stat(privPath); errors.Is(err, os.ErrNotExist) {
		comment := "relay-" + sanitizeComment(deviceName)
		cmd := exec.Command("ssh-keygen", "-t", "ed25519", "-f", privPath, "-N", "", "-C", comment)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return "", "", fmt.Errorf("ssh-keygen failed: %v (%s)", err, strings.TrimSpace(string(out)))
		}
	}
	_ = restrictFilePerms(privPath)
	b, err := os.ReadFile(pubPath)
	if err != nil {
		return "", "", fmt.Errorf("cannot read public key %s: %w", pubPath, err)
	}
	return privPath, strings.TrimSpace(string(b)), nil
}

func sanitizeComment(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "device"
	}
	return b.String()
}

func ensureSSHConfig(host string, user string, port int, privPath string) error {
	if host == "" {
		return nil
	}
	if user == "" {
		user = "relay"
	}
	if port == 0 {
		port = 22
	}
	sshDir := filepath.Join(homeDir(), ".ssh")
	_ = os.MkdirAll(sshDir, 0700)
	cfgPath := filepath.Join(sshDir, "config")
	existing := ""
	if b, err := os.ReadFile(cfgPath); err == nil {
		existing = string(b)
	}
	begin := "# BEGIN AI-RELAY-SERVER"
	end := "# END AI-RELAY-SERVER"
	block := fmt.Sprintf("%s\nHost relay-server\n  HostName %s\n  User %s\n  Port %d\n  IdentityFile %s\n  IdentitiesOnly yes\n  StrictHostKeyChecking accept-new\n%s\n",
		begin, host, user, port, strings.ReplaceAll(privPath, "\\", "/"), end)

	var updated string
	if i := strings.Index(existing, begin); i >= 0 {
		if j := strings.Index(existing[i:], end); j >= 0 {
			updated = existing[:i] + block + existing[i+j+len(end):]
		} else {
			updated = existing[:i] + block
		}
	} else {
		if existing != "" && !strings.HasSuffix(existing, "\n") {
			existing += "\n"
		}
		updated = existing + "\n" + block
	}
	return writeSecretFile(cfgPath, []byte(strings.TrimLeft(updated, "\n")))
}

func configureGitCredentials(githubUser, githubToken string) error {
	if githubToken == "" {
		return nil
	}
	if githubUser == "" {
		githubUser = "x-access-token"
	}
	credPath := filepath.Join(homeDir(), ".git-credentials")
	line := fmt.Sprintf("https://%s:%s@github.com", githubUser, githubToken)

	var lines []string
	if b, err := os.ReadFile(credPath); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			l = strings.TrimSpace(l)
			if l == "" || strings.HasSuffix(l, "@github.com") {
				continue
			}
			lines = append(lines, l)
		}
	}
	lines = append(lines, line)
	if err := writeSecretFile(credPath, []byte(strings.Join(lines, "\n")+"\n")); err != nil {
		return err
	}

	if _, err := exec.LookPath("git"); err == nil {
		// Empty credential.helper first resets system-level helpers (like Windows Git Credential Manager / macOS osxkeychain)
		_ = exec.Command("git", "config", "--global", "--unset-all", "credential.helper").Run()
		_ = exec.Command("git", "config", "--global", "--add", "credential.helper", "").Run()
		_ = exec.Command("git", "config", "--global", "--add", "credential.helper", "store").Run()
		// Set user.name if not configured yet
		if out, err := exec.Command("git", "config", "--global", "user.name").Output(); err != nil || strings.TrimSpace(string(out)) == "" {
			_ = exec.Command("git", "config", "--global", "user.name", githubUser).Run()
		}
		if out, err := exec.Command("git", "config", "--global", "user.email").Output(); err != nil || strings.TrimSpace(string(out)) == "" {
			_ = exec.Command("git", "config", "--global", "user.email", githubUser+"@users.noreply.github.com").Run()
		}
	}
	return nil
}

func detectOSLabel() string {
	if os.Getenv("TERMUX_VERSION") != "" {
		return "android-termux"
	}
	return runtime.GOOS + "/" + runtime.GOARCH
}

func defaultDeviceName() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "device-" + runtime.GOOS
	}
	return h
}

func runGit(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never")
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func detectGitHead(dir string) (branch string, sha string) {
	if _, err := exec.LookPath("git"); err != nil {
		return "", ""
	}
	b, err := runGit(dir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", ""
	}
	s, err := runGit(dir, "rev-parse", "--short", "HEAD")
	if err != nil {
		return b, ""
	}
	return b, s
}
