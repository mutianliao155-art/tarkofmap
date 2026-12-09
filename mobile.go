package main

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// 手机端固定在同一个端口、同一个令牌上，这样地址可以收藏，不必每局重新扫码。
const (
	phonePortFile    = "phone-port.txt"
	phoneTokenFile   = "phone-token.txt"
	phoneDefaultPort = "8769"
)

// phoneConfig 读取固定的端口与令牌；首次运行生成令牌并写到程序目录。
func phoneConfig(dir string) (port, token string) {
	port = phoneDefaultPort
	if data, err := os.ReadFile(filepath.Join(dir, phonePortFile)); err == nil {
		if value, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(string(data), "\uFEFF"))); err == nil && value > 0 && value < 65536 {
			port = strconv.Itoa(value)
		}
	}
	path := filepath.Join(dir, phoneTokenFile)
	if data, err := os.ReadFile(path); err == nil {
		if value := strings.TrimSpace(string(data)); len(value) >= 32 && isHex(value) {
			return port, value
		}
	}
	var key [24]byte
	if _, err := rand.Read(key[:]); err != nil {
		return port, ""
	}
	token = hex.EncodeToString(key[:])
	// 原子写：令牌只生成一次，半截文件会让下次启动重新生成一个新令牌 ——
	// 手机上收藏的地址与已配好的面板全部失效，而且没有任何提示。
	// 注意 writeFileAtomic 建临时文件用的是 0o644（Windows 上 perm 只影响只读属性，
	// 真正的访问控制来自目录 ACL，所以与原来的 0o600 没有实际差别）。
	if err := writeFileAtomic(path, []byte(token+"\n")); err != nil {
		// 写不进令牌文件，手机端这一轮就用不了；只留日志没人看得见，顺手弹一下。
		logEvent("phone token file %s: %v", path, err)
		messageBox(fmt.Sprintf("手机令牌写不进 %s：\v%v\n这一轮手机端用不了，但地图本身不受影响。", path, err), "塔科夫本地地图")
	}
	return port, token
}

func isHex(value string) bool {
	for _, c := range value {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

func mobileListeners(port string) ([]net.Listener, error) {
	interfaces, _ := net.Interfaces()
	var listeners []net.Listener
	var cause error
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, _ := iface.Addrs()
		for _, address := range addresses {
			prefix, err := netip.ParsePrefix(address.String())
			if err != nil || !prefix.Addr().Is4() || !prefix.Addr().IsPrivate() {
				continue
			}
			listener, err := net.Listen("tcp4", net.JoinHostPort(prefix.Addr().String(), port))
			if err != nil {
				if cause == nil {
					cause = err
				}
				continue
			}
			listeners = append(listeners, listener)
		}
	}
	if len(listeners) == 0 {
		if cause != nil {
			return nil, cause
		}
		return nil, fmt.Errorf("no private IPv4 network interface")
	}
	return listeners, nil
}

func mobileAccess(app http.Handler, listeners []net.Listener, prefix string, hosts []string) []string {
	allowed := make(map[string]bool, len(hosts))
	for _, host := range hosts {
		allowed[host] = true
	}
	var urls []string
	for _, listener := range listeners {
		host := listener.Addr().String()
		urls = append(urls, "http://"+host+prefix+"/")
		view := http.StripPrefix(prefix, app)
		server := http.Server{ReadHeaderTimeout: headerTimeout, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !allowed[r.Host] || !strings.HasPrefix(r.URL.Path, prefix+"/") {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Referrer-Policy", "no-referrer")
			w.Header().Set("Cache-Control", "no-store")
			view.ServeHTTP(w, r)
		})}
		go func(listener net.Listener, server *http.Server) {
			if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
				logEvent("phone server %s 停了: %v", listener.Addr(), err)
			}
		}(listener, &server)
	}
	return urls
}
