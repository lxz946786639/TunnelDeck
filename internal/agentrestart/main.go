package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	controlDir      = "/run/tunneldeck"
	pollPeriod      = 250 * time.Millisecond
	restartRequest  = "restart.request"
	restartAck      = "restart.ack"
	openVPNPID      = "openvpn.pid"
	namespaceRequest      = "namespace-diagnostic.request"
	namespaceResponse     = "namespace-diagnostic.response"
	natChainComment       = "tunneldeck"
	tunDevicePath         = "/dev/net/tun"
	ipForwardProcPath     = "/proc/sys/net/ipv4/ip_forward"
)

func main() {
	request := filepath.Join(controlDir, restartRequest)
	ack := filepath.Join(controlDir, restartAck)
	namespaceRequestPath := filepath.Join(controlDir, namespaceRequest)
	namespaceResponsePath := filepath.Join(controlDir, namespaceResponse)
	done := make(chan os.Signal, 1)
	signal.Notify(done, os.Interrupt, syscall.SIGTERM)
	_ = os.MkdirAll(controlDir, 0700)
	_ = os.Remove(ack)
	last := ""
	ticker := time.NewTicker(pollPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			fmt.Fprintln(os.Stdout, "tunneldeck-openvpn-restart: stopping")
			return
		case <-ticker.C:
			if handleNamespaceDiagnostic(namespaceRequestPath, namespaceResponsePath) {
				continue
			}
			body, err := os.ReadFile(request)
			if err != nil {
				continue
			}
			token := strings.TrimSpace(string(body))
			if token == "" || token == last {
				continue
			}
			pidBody, err := os.ReadFile(filepath.Join(controlDir, openVPNPID))
			if err != nil {
				fmt.Fprintln(os.Stderr, "tunneldeck-openvpn-restart: cannot read OpenVPN PID:", err)
				continue
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(pidBody)))
			if err != nil || pid <= 0 {
				fmt.Fprintln(os.Stderr, "tunneldeck-openvpn-restart: invalid OpenVPN PID")
				continue
			}
			process, err := os.FindProcess(pid)
			if err != nil {
				fmt.Fprintln(os.Stderr, "tunneldeck-openvpn-restart: cannot find OpenVPN process:", err)
				continue
			}
			// Publish the acknowledgement BEFORE signalling: OpenVPN can exit
			// within tens of milliseconds of the SIGTERM, and the supervisor
			// checks for the ack the moment the process exits. Writing it
			// afterwards races that check and can misclassify a controlled
			// restart as a crash. 0666 because the low-privilege agent (uid
			// 999) reads this file in the shared control volume; the token is
			// a random UUID and the directory is not listable, so this is safe
			// — same convention as the diagnostic and probe response files.
			temp := ack + ".tmp"
			if err := os.WriteFile(temp, []byte(token+"\n"), 0666); err != nil {
				fmt.Fprintln(os.Stderr, "tunneldeck-openvpn-restart: cannot write acknowledgement:", err)
				continue
			}
			if err := os.Rename(temp, ack); err != nil {
				_ = os.Remove(temp)
				fmt.Fprintln(os.Stderr, "tunneldeck-openvpn-restart: cannot publish acknowledgement:", err)
				continue
			}
			if err := process.Signal(syscall.SIGTERM); err != nil {
				_ = os.Remove(ack)
				fmt.Fprintln(os.Stderr, "tunneldeck-openvpn-restart: cannot stop OpenVPN:", err)
				continue
			}
			last = token
			fmt.Fprintln(os.Stdout, "tunneldeck-openvpn-restart: controlled restart requested")
			_ = os.Remove(request)
			return
		}
	}
}

func handleNamespaceDiagnostic(requestPath, responsePath string) bool {
	_ = os.Remove(responsePath)
	body, err := os.ReadFile(requestPath)
	if err != nil {
		if os.IsNotExist(err) {
			return false
		}
		fmt.Fprintln(os.Stderr, "tunneldeck-openvpn-restart: cannot read namespace request:", err)
		return false
	}
	fmt.Fprintln(os.Stderr, "tunneldeck-openvpn-restart: namespace diagnostic requested")
	defer func() { _ = os.Remove(requestPath) }()

	// The request file contains the check name on the first line (e.g. "nat_chain",
	// "tun_forwarding") and a unique token on the second line. Parse the check name
	// from the first line; the token is not used for correlation here.
	lines := strings.Split(string(body), "\n")
	check := strings.TrimSpace(lines[0])
	if check == "" {
		return false
	}

	var status string
	details := map[string]any{}

	switch check {
	case "nat_chain":
		output, err := exec.Command("iptables", "-t", "nat", "-S", "POSTROUTING").CombinedOutput()
		status = "ok"
		details["chain"] = "POSTROUTING"
		details["comment"] = natChainComment
		if err != nil {
			status = "failed"
			details["error"] = strings.TrimSpace(string(output))
		} else if !strings.Contains(string(output), "--comment "+natChainComment) {
			status = "failed"
			details["error"] = "tunneldeck NAT rule is not present"
		}
	case "tun_forwarding":
		// Check IPv4 forwarding in this namespace.
		ipForwardData, err := os.ReadFile(ipForwardProcPath)
		if err != nil || strings.TrimSpace(string(ipForwardData)) != "1" {
			status = "failed"
			details["error"] = "IPv4 forwarding is disabled"
		} else if _, err := os.Stat(tunDevicePath); err != nil {
			status = "failed"
			details["error"] = "/dev/net/tun is unavailable"
		} else {
			status = "ok"
			details["ip_forward"] = 1
			details["tun_device"] = true
		}
	default:
		status = "failed"
		details["error"] = "unsupported namespace diagnostic check"
	}

	result := map[string]any{"check": check, "status": status, "details": details}
	encoded, err := json.Marshal(result)
	if err != nil {
		fmt.Fprintln(os.Stderr, "tunneldeck-openvpn-restart: cannot encode namespace diagnostic:", err)
		return true
	}
	temp := responsePath + ".tmp"
	if err := os.WriteFile(temp, encoded, 0666); err != nil {
		fmt.Fprintln(os.Stderr, "tunneldeck-openvpn-restart: cannot write namespace diagnostic:", err)
		return true
	}
	if err := os.Rename(temp, responsePath); err != nil {
		_ = os.Remove(temp)
		fmt.Fprintln(os.Stderr, "tunneldeck-openvpn-restart: cannot publish namespace diagnostic:", err)
		return true
	}
	fmt.Fprintln(os.Stderr, "tunneldeck-openvpn-restart: namespace diagnostic published")
	// Return immediately so the next diagnostic request can be processed.
	// The agent polls the response file at 100ms intervals and removes both
	// files after reading, so no sleep is needed here.
	return true
}
