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
	natRequest      = "nat-diagnostic.request"
	natResponse     = "nat-diagnostic.response"
	natChainComment = "tunneldeck"
)

func main() {
	request := filepath.Join(controlDir, restartRequest)
	ack := filepath.Join(controlDir, restartAck)
	natRequestPath := filepath.Join(controlDir, natRequest)
	natResponsePath := filepath.Join(controlDir, natResponse)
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
			if handleNATDiagnostic(natRequestPath, natResponsePath) {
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
			if err := process.Signal(syscall.SIGTERM); err != nil {
				fmt.Fprintln(os.Stderr, "tunneldeck-openvpn-restart: cannot stop OpenVPN:", err)
				continue
			}
			last = token
			temp := ack + ".tmp"
			if err := os.WriteFile(temp, []byte(token+"\n"), 0600); err != nil {
				fmt.Fprintln(os.Stderr, "tunneldeck-openvpn-restart: cannot write acknowledgement:", err)
				continue
			}
			if err := os.Rename(temp, ack); err != nil {
				_ = os.Remove(temp)
				fmt.Fprintln(os.Stderr, "tunneldeck-openvpn-restart: cannot publish acknowledgement:", err)
				continue
			}
			fmt.Fprintln(os.Stdout, "tunneldeck-openvpn-restart: controlled restart requested")
			_ = os.Remove(request)
			return
		}
	}
}

func handleNATDiagnostic(requestPath, responsePath string) bool {
	_ = os.Remove(responsePath)
	body, err := os.ReadFile(requestPath)
	if err != nil {
		if os.IsNotExist(err) {
			return false
		}
		fmt.Fprintln(os.Stderr, "tunneldeck-openvpn-restart: cannot read NAT request:", err)
		return false
	}
	fmt.Fprintln(os.Stderr, "tunneldeck-openvpn-restart: NAT diagnostic requested")
	token := strings.TrimSpace(string(body))
	if token == "" {
		return false
	}
	defer func() { _ = os.Remove(requestPath) }()
	output, err := exec.Command("iptables", "-t", "nat", "-S", "POSTROUTING").CombinedOutput()
	status := "ok"
	details := map[string]any{"chain": "POSTROUTING", "comment": natChainComment}
	if err != nil {
		status = "failed"
		details["error"] = strings.TrimSpace(string(output))
	} else if !strings.Contains(string(output), "--comment "+natChainComment) {
		status = "failed"
		details["error"] = "tunneldeck NAT rule is not present"
	}
	result := map[string]any{"check": "nat_chain", "status": status, "details": details}
	encoded, err := json.Marshal(result)
	if err != nil {
		fmt.Fprintln(os.Stderr, "tunneldeck-openvpn-restart: cannot encode NAT diagnostic:", err)
		return true
	}
	temp := responsePath + ".tmp"
	if err := os.WriteFile(temp, encoded, 0666); err != nil {
		fmt.Fprintln(os.Stderr, "tunneldeck-openvpn-restart: cannot write NAT diagnostic:", err)
		return true
	}
	if err := os.Rename(temp, responsePath); err != nil {
		_ = os.Remove(temp)
		fmt.Fprintln(os.Stderr, "tunneldeck-openvpn-restart: cannot publish NAT diagnostic:", err)
		return true
	}
	fmt.Fprintln(os.Stderr, "tunneldeck-openvpn-restart: NAT diagnostic published")
	// Keep the response for a short window so the agent can pick it up even
	// when it polls slightly later than the helper's 250ms tick. The next
	// request removes the stale file before writing a new one.
	time.Sleep(5 * time.Second)
	return true
}
