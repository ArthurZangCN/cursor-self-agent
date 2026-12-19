package run

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

var loginURLRE = regexp.MustCompile(`https://cursor\.com/loginDeepControl\S+`)

// LoggedInText reports whether cursor-agent status output means the CLI has tokens.
func LoggedInText(text string) bool {
	lower := strings.ToLower(text)
	if strings.Contains(lower, "not logged in") {
		return false
	}
	return strings.Contains(lower, "logged in")
}

// ExtractLoginURL returns the one-time browser link printed by cursor-agent login.
func ExtractLoginURL(text string) string {
	return loginURLRE.FindString(text)
}

// CLILoggedIn runs `cursor-agent status`.
func CLILoggedIn(ctx context.Context, bin string) bool {
	if bin == "" {
		bin = "cursor-agent"
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(cctx, bin, "status").CombinedOutput()
	return LoggedInText(string(out))
}

// StartLogin runs cursor-agent login once. onURL is called when the browser link is printed.
// The process waits until the browser confirmation finishes or ctx ends.
func StartLogin(ctx context.Context, bin string, onURL func(string)) error {
	if bin == "" {
		bin = "cursor-agent"
	}
	cmd := exec.CommandContext(ctx, bin, "login")
	cmd.Env = os.Environ()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return err
	}
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		sent := false
		for sc.Scan() {
			if sent {
				continue
			}
			if url := ExtractLoginURL(sc.Text()); url != "" {
				sent = true
				if onURL != nil {
					onURL(url)
				}
			}
		}
		_, _ = io.Copy(io.Discard, stdout)
	}()
	err = cmd.Wait()
	<-readDone
	return err
}
