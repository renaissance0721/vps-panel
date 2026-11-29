package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"time"
)

// probeHY2Service performs a real authenticated loopback request through a
// temporary sing-box client. No external service or public network is needed.
func probeHY2Service(ctx context.Context, binary, dir string, proxy desiredProxy) error {
	if proxy.Protocol != "hysteria2" || proxy.Hysteria2 == nil || len(proxy.Clients) == 0 || proxy.Clients[0].Password == "" {
		return errUnsupportedManagedConfig
	}
	backend, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return errors.New("Hysteria2 health endpoint could not be started")
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "vps-panel-hy2-ok") }), ReadHeaderTimeout: 3 * time.Second}
	go func() { _ = server.Serve(backend) }()
	defer server.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return errors.New("Hysteria2 health client port unavailable")
	}
	clientPort := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		return err
	}
	serverAddress := "127.0.0.1"
	if proxy.Listen == "::" {
		serverAddress = "::1"
	}
	outbound := map[string]any{"type": "hysteria2", "tag": "hy2", "server": serverAddress, "server_port": proxy.Port,
		"password": proxy.Clients[0].Password, "tls": map[string]any{"enabled": true, "server_name": proxy.ServerName, "insecure": true}}
	if proxy.Hysteria2.ObfsPassword != "" {
		outbound["obfs"] = map[string]any{"type": "salamander", "password": proxy.Hysteria2.ObfsPassword}
	}
	configuration := map[string]any{"inbounds": []any{map[string]any{"type": "http", "listen": "127.0.0.1", "listen_port": clientPort}},
		"outbounds": []any{outbound}, "route": map[string]any{"final": "hy2"}}
	data, err := json.Marshal(configuration)
	if err != nil {
		return err
	}
	path, err := writeTemporaryFile(dir, ".health-*.json", data, 0600)
	if err != nil {
		return errors.New("Hysteria2 health client configuration could not be prepared")
	}
	defer os.Remove(path)
	probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	command := exec.CommandContext(probeCtx, binary, "run", "-c", path)
	command.Stdout, command.Stderr = io.Discard, io.Discard
	if err := command.Start(); err != nil {
		return errors.New("Hysteria2 health client could not be started")
	}
	defer func() {
		_ = command.Process.Kill()
		_ = command.Wait()
	}()
	proxyURL := &url.URL{Scheme: "http", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(clientPort))}
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL), DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: time.Second}
	for probeCtx.Err() == nil {
		request, err := http.NewRequestWithContext(probeCtx, http.MethodGet, "http://"+backend.Addr().String()+"/health", nil)
		if err != nil {
			return errors.New("Hysteria2 health request could not be created")
		}
		response, err := client.Do(request)
		if err == nil {
			body, readErr := io.ReadAll(io.LimitReader(response.Body, 64))
			response.Body.Close()
			if readErr == nil && response.StatusCode == http.StatusOK && string(body) == "vps-panel-hy2-ok" {
				return nil
			}
		}
		if err := waitForXray(probeCtx, 250*time.Millisecond); err != nil {
			break
		}
	}
	return errors.New("Hysteria2 authenticated loopback health check failed")
}
