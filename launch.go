package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"time"
)

// uiURL turns a listen address into a browsable URL (0.0.0.0/"" → 127.0.0.1).
func uiURL(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "http://" + listen + "/"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/"
}

// running reports whether a gpdt instance answers at url.
func running(url string) bool {
	c := http.Client{Timeout: time.Second}
	r, err := c.Get(url + "api/state")
	if err != nil {
		return false
	}
	r.Body.Close()
	return r.StatusCode == http.StatusOK
}

func waitUp(url string, d time.Duration) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if running(url) {
			return true
		}
	}
	return false
}

func openBrowser(url string) {
	if os.Geteuid() == 0 {
		fmt.Println("gpdt is running:", url) // don't start a browser as root
		return
	}
	if err := exec.Command("xdg-open", url).Start(); err != nil {
		fmt.Println("gpdt is running:", url)
	}
}

func notify(msg string) {
	fmt.Fprintln(os.Stderr, "gpdt:", msg)
	exec.Command("notify-send", "-a", "gpdt", "-i", "gpdt", "gpdt", msg).Run()
}

// launcher handles a second launch (e.g. from the app menu): open the UI of
// the running daemon, or start the service and then open it. It returns true
// when this process should exit instead of becoming the daemon.
func launcher(listen string) bool {
	url := uiURL(listen)
	if running(url) {
		openBrowser(url)
		return true
	}
	if os.Geteuid() == 0 {
		return false // become the daemon
	}
	// Unprivileged: ask systemd (polkit prompts if needed) to start the daemon.
	if err := exec.Command("systemctl", "start", "gpdt.service").Run(); err != nil {
		notify("not running, and the gpdt service could not be started (run: sudo make install)")
		os.Exit(1)
	}
	if !waitUp(url, 10*time.Second) {
		notify("service started but the UI is not answering at " + url)
		os.Exit(1)
	}
	openBrowser(url)
	return true
}
