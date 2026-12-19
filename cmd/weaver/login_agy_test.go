package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestLoginAgyBrowserLinkBackupAndRestore(t *testing.T) {
	home := t.TempDir()
	tokDir := filepath.Join(home, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(tokDir, 0o700); err != nil {
		t.Fatal(err)
	}
	tokPath := filepath.Join(tokDir, "antigravity-oauth-token")
	orig := `{"token":{"access_token":"old"}}`
	if err := os.WriteFile(tokPath, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}

	// Fake $BROWSER catches the OAuth URL printed by agy.
	caughtFile := filepath.Join(t.TempDir(), "caught.txt")
	browserScript := filepath.Join(t.TempDir(), "browser.sh")
	if err := os.WriteFile(browserScript, []byte("#!/bin/sh\nprintf '%s\\n' \"$1\" > "+caughtFile+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BROWSER", browserScript)

	// Case 1: login cancelled/failed restores the backed-up token.
	failScript := filepath.Join(t.TempDir(), "agy-fail.sh")
	if err := os.WriteFile(failScript, []byte("#!/bin/sh\necho '  https://accounts.google.com/o/oauth2/auth?client_id=test&state=1'\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	oldStdin := os.Stdin
	os.Stdin = r
	err = loginAgy("acct_agy", []string{failScript}, map[string]string{"HOME": home})
	os.Stdin = oldStdin
	_ = r.Close()
	if err == nil {
		t.Fatal("expected error when agy login fails")
	}
	gotOrig, err := os.ReadFile(tokPath)
	if err != nil || string(gotOrig) != orig {
		t.Fatalf("original token not restored: got=%q err=%v", string(gotOrig), err)
	}
	// Wait briefly for the async browser goroutine to write the caught URL.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if data, readErr := os.ReadFile(caughtFile); readErr == nil && strings.Contains(string(data), "https://accounts.google.com/o/oauth2/auth") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if data, readErr := os.ReadFile(caughtFile); readErr != nil || !strings.Contains(string(data), "client_id=test") {
		t.Fatalf("BROWSER did not receive OAuth URL: data=%q err=%v", string(data), readErr)
	}

	// Case 2: successful login writes new token and cleans up backup.
	okScript := filepath.Join(t.TempDir(), "agy-ok.sh")
	if err := os.WriteFile(okScript, []byte("#!/bin/sh\nread code\nprintf '{\"token\":{\"access_token\":\"new-%s\"}}' \"$code\" > \"$HOME/.gemini/antigravity-cli/antigravity-oauth-token\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	r2, w2, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w2.WriteString("authcode123\n")
	_ = w2.Close()
	os.Stdin = r2
	err = loginAgy("acct_agy", []string{okScript}, map[string]string{"HOME": home})
	os.Stdin = oldStdin
	_ = r2.Close()
	if err != nil {
		t.Fatalf("loginAgy succeeded case failed: %v", err)
	}
	gotNew, err := os.ReadFile(tokPath)
	if err != nil || !strings.Contains(string(gotNew), "new-authcode123") {
		t.Fatalf("new token not written: got=%q err=%v", string(gotNew), err)
	}
	if _, err := os.Stat(tokPath + ".login-bak"); !os.IsNotExist(err) {
		t.Fatalf("backup file still exists: %v", err)
	}
}

func openTestPTY(t *testing.T) (master, slave *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("unable to open /dev/ptmx: %v", err)
	}
	var unlock int32
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), 0x40045431 /* TIOCSPTLCK */, uintptr(unsafe.Pointer(&unlock))); errno != 0 {
		_ = master.Close()
		t.Fatalf("TIOCSPTLCK failed: %v", errno)
	}
	var ptn uint32
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), 0x80045430 /* TIOCGPTN */, uintptr(unsafe.Pointer(&ptn))); errno != 0 {
		_ = master.Close()
		t.Fatalf("TIOCGPTN failed: %v", errno)
	}
	slave, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", ptn), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		_ = master.Close()
		t.Fatalf("open /dev/pts/%d failed: %v", ptn, err)
	}
	return master, slave
}

func TestLoginAgyControllingTTYHelper(t *testing.T) {
	script := os.Getenv("WEAVER_TEST_AGY_SCRIPT")
	home := os.Getenv("WEAVER_TEST_AGY_HOME")
	if script == "" || home == "" {
		return
	}
	if err := loginAgy("acct_agy", []string{script}, map[string]string{"HOME": home}); err != nil {
		t.Fatalf("loginAgy in controlling PTY failed: %v", err)
	}
}

// TestLoginAgyControllingTTYDoesNotStealInput verifies that when loginAgy runs
// inside a real terminal / embedded PTY and agy reads the authorization code
// directly from /dev/tty (while stdin is a stream-json pipe), loginAgy does not
// consume the pasted line from os.Stdin and closes stdin once the token file is
// written so agy exits cleanly on the first Enter.
func TestLoginAgyControllingTTYDoesNotStealInput(t *testing.T) {
	home := t.TempDir()
	tokDir := filepath.Join(home, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(tokDir, 0o700); err != nil {
		t.Fatal(err)
	}
	tokPath := filepath.Join(tokDir, "antigravity-oauth-token")

	// Simulate real agy: prints OAuth URL + prompt, reads the auth code from
	// /dev/tty (NOT fd 0), writes the token file, then waits for EOF on fd 0.
	fakeAgy := filepath.Join(t.TempDir(), "fake-agy.sh")
	body := `#!/bin/sh
echo 'Authentication required. Please visit the URL to log in:' >&2
echo '  https://accounts.google.com/o/oauth2/auth?client_id=test&state=pty' >&2
echo 'Or, paste the authorization code here and press Enter:' >&2
IFS= read -r code < /dev/tty
printf '{"token":{"access_token":"tty-%s"}}' "$code" > "$HOME/.gemini/antigravity-cli/antigravity-oauth-token"
# Block on stream-json stdin until loginAgy closes stdinPipe.
cat > /dev/null
`
	if err := os.WriteFile(fakeAgy, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}

	master, slave := openTestPTY(t)
	defer master.Close()

	cmd := exec.Command(os.Args[0], "-test.run=^TestLoginAgyControllingTTYHelper$")
	cmd.Env = append(os.Environ(),
		"WEAVER_TEST_AGY_SCRIPT="+fakeAgy,
		"WEAVER_TEST_AGY_HOME="+home,
	)
	cmd.Stdin = slave
	cmd.Stdout = slave
	cmd.Stderr = slave
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
		Ctty:    0,
	}
	if err := cmd.Start(); err != nil {
		_ = slave.Close()
		t.Fatalf("start helper failed: %v", err)
	}
	_ = slave.Close()

	outCh := make(chan []byte, 1)
	promptSeen := make(chan struct{})
	go func() {
		var buf bytes.Buffer
		tmp := make([]byte, 4096)
		signaled := false
		for {
			n, err := master.Read(tmp)
			if n > 0 {
				buf.Write(tmp[:n])
				if !signaled && strings.Contains(buf.String(), "paste the authorization code") {
					signaled = true
					close(promptSeen)
				}
			}
			if err != nil {
				break
			}
		}
		outCh <- buf.Bytes()
	}()

	select {
	case <-promptSeen:
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("timed out waiting for auth prompt; output=%q", string(<-outCh))
	}

	// Send ONLY ONE line — if loginAgy steals it from os.Stdin, fake-agy will hang.
	if _, err := master.Write([]byte("single-paste-code\n")); err != nil {
		_ = cmd.Process.Kill()
		t.Fatalf("write auth code failed: %v", err)
	}

	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()
	select {
	case err := <-waitDone:
		if err != nil {
			t.Fatalf("helper failed: %v; output=%q", err, string(<-outCh))
		}
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("loginAgy hung after single authorization code paste; output=%q", string(<-outCh))
	}

	got, err := os.ReadFile(tokPath)
	if err != nil || !strings.Contains(string(got), "tty-single-paste-code") {
		t.Fatalf("token not written from /dev/tty input: got=%q err=%v", string(got), err)
	}
}
