package phone

// mobile.go（原移动网关）：手机端固定端口 + 令牌 + 局域网监听 + 白名单网关。
//
// 网关后面挂的是**整张桌面路由表**，所以这里是手机端的唯一入口：先卡 Host 与令牌前缀，
// 再过路径白名单。不在白名单的路径回 404（与「没这个端点」一致，不告诉对方桌面端有它）。

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"tarkovmap/internal/fsutil"
)

// 手机端固定在同一个端口、同一个令牌上，这样地址可以收藏，不必每局重新扫码。
const (
	PortFile      = "phone-port.txt"
	TokenFile     = "phone-token.txt"
	DefaultPort   = "8769"
	tokenByteSize = 24 // 24 字节 = 48 位 hex
)

// Config 读取固定的端口与令牌；首次运行生成令牌并写到程序目录。
func Config(dir string) (port, token string) {
	port = DefaultPort
	if data, err := os.ReadFile(filepath.Join(dir, PortFile)); err == nil {
		if value, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(string(data), "\uFEFF"))); err == nil && value > 0 && value < 65536 {
			port = strconv.Itoa(value)
		}
	}
	path := filepath.Join(dir, TokenFile)
	if data, err := os.ReadFile(path); err == nil {
		if value := strings.TrimSpace(string(data)); len(value) >= 32 && isHex(value) {
			return port, value
		}
	}
	var key [tokenByteSize]byte
	if _, err := rand.Read(key[:]); err != nil {
		return port, ""
	}
	token = hex.EncodeToString(key[:])
	// 原子写：令牌只生成一次，半截文件会让下次启动重新生成一个新令牌 ——
	// 手机上收藏的地址与已配好的面板全部失效，而且没有任何提示。
	// 注意 fsutil.WriteFileAtomic 建临时文件用的是 0o644（Windows 上 perm 只影响只读属性，
	// 真正的访问控制来自目录 ACL，所以与原来的 0o600 没有实际差别）。
	if err := fsutil.WriteFileAtomic(path, []byte(token+"\n")); err != nil {
		// 写不进令牌文件，手机端这一轮就用不了；只留日志没人看得见，顺手弹一下。
		logEvent("phone token file %s: %v", path, err)
		alert(fmt.Sprintf("手机令牌写不进 %s：\v%v\n这一轮手机端用不了，但地图本身不受影响。", path, err), "塔科夫本地地图")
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

// IsHex 是 isHex 的导出名（根包 security_p2_test.go 的令牌往返用例还在调老名字，
// 实现只留这一份，桥接只转发）。
func IsHex(value string) bool { return isHex(value) }

// Listeners 在每一块私有 IPv4 网卡上监听同一个端口。
func Listeners(port string) ([]net.Listener, error) {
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

// 手机端白名单：剥离令牌前缀后只放行「手机行动面板 + 它自己会拉的那几类资源」。
//
// 为什么必须有它：网关后面挂的是整张桌面路由表。desktopOnly 只挡了写操作，读端点
// （/layers、/tasks-selected、/task-points…）仍然对局域网敞开；/phone/open 更是会在
// **电脑上**跑 adb。手机页面真正用到的只有下面这些（对照 phone.html 的 fetch 与
// ../item-icons/、../guide-images/ 以及 routes_phone.go 的 PWA 图标/manifest）。
//
// 新增手机资源时**两处一起改**：这里加路径，并在 mobile_gateway_test.go 补正控；
// 只有负控的测试挡不住「顺手把整棵树放行」。
var allowedExact = map[string]bool{
	// 页面本身：/phone 会 302 到 /phone/，两者经 path.Clean 都是 "/phone"。
	"/phone":                      true,
	"/phone/board":                true,
	"/phone/map":                  true, // 手机端局域网「只读实时地图」（清单 54）
	"/phone/snap":                 true,
	"/phone/loot":                 true,
	"/phone/find":                 true,
	"/phone/manifest.webmanifest": true, // 手机「添加到主屏幕」
	"/phone/icon-192.svg":         true,
	"/phone/icon-512.svg":         true,
	"/manifest.webmanifest":       true, // 桌面页的 manifest（手机端旧标签页可能残留）
	"/app-version":                true,
	// 注意：**没有** "/" —— 手机首页就是 /phone/，放行 "/" 等于把整张桌面地图页
	// 连同它的资源路径交给手机。也**没有** /phone/open（在电脑上跑 adb）。
}

// allowedPrefixes 是手机页会用到的静态资源目录。
// phone.html 里写的是相对页面 "../item-icons/"、"../guide-images/"（页面在 /<token>/phone/），
// 剥掉令牌前缀之后正好是 "/item-icons/"、"/guide-images/"。
// "/maps/" 只给手机地图加载只读底图（SVG / PNG）；它仍是静态资源目录，
// 不含任何桌面控制端点。
var allowedPrefixes = []string{
	"/item-icons/",
	"/guide-images/",
	"/voice/",
	"/maps/",
}

// PathAllowed 判断剥离令牌前缀后的路径要不要放行。
//
// 先 path.Clean 再判断："/phone/../quit"、"//quit"、"item-icons/../quit" 这类
// 「看着落在白名单里、实际指向桌面端点」的路径必须直接 404。StripPrefix 之后的 mux
// 对含 ".." 的路径只会 301 回规范化地址，但安全不许押在别人的实现上。
func PathAllowed(p string) bool {
	if p == "" || p[0] != '/' {
		return false
	}
	clean := path.Clean(p)
	// 只容许多一个尾斜杠（"/phone/" 是页面地址）；其余折叠（".."、"/./"、"//"）一律拒。
	if clean != p && clean+"/" != p {
		return false
	}
	if allowedExact[clean] {
		return true
	}
	for _, prefix := range allowedPrefixes {
		if strings.HasPrefix(clean, prefix) {
			return true
		}
	}
	return false
}

// Gateway 是手机端的唯一入口：先卡 Host 与令牌前缀，再过路径白名单。
// 不在白名单的路径回 404（与「没这个端点」一致，不告诉对方桌面端有它）。
func Gateway(app http.Handler, prefix string, hosts []string) http.Handler {
	allowed := make(map[string]bool, len(hosts))
	for _, host := range hosts {
		allowed[host] = true
	}
	view := http.StripPrefix(prefix, app)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allowed[r.Host] || !strings.HasPrefix(r.URL.Path, prefix+"/") {
			http.NotFound(w, r)
			return
		}
		if !PathAllowed(strings.TrimPrefix(r.URL.Path, prefix)) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		view.ServeHTTP(w, r)
	})
}

// URLs 按监听地址算出手机端地址（一块网卡一条），不启动服务。
func URLs(listeners []net.Listener, prefix string) []string {
	urls := make([]string, 0, len(listeners))
	for _, listener := range listeners {
		urls = append(urls, "http://"+listener.Addr().String()+prefix+"/")
	}
	return urls
}

// Access 起手机端网关，返回手机地址。
//
// PanelURL 必须**在这里、go server.Serve 之前**写好：/phone/open 的读点跑在服务
// goroutine 里，先启动再赋值既是 data race，也可能让手机上点「推到手机」读到空串
// （回一句「地址还没算出来」）。写在 go 之前，happens-before 由 go 语句建立；
// 启动之后这个值只有读点，根包 main.go 里不许再写。
func Access(app http.Handler, listeners []net.Listener, prefix string, hosts []string) []string {
	urls := URLs(listeners, prefix)
	if len(urls) > 0 {
		SetPanelURL(strings.TrimRight(urls[0], "/") + "/phone/")
	}
	gateway := Gateway(app, prefix, hosts)
	for _, listener := range listeners {
		server := http.Server{ReadHeaderTimeout: currentHeaderTimeout(), Handler: gateway}
		go func(listener net.Listener, server *http.Server) {
			if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
				logEvent("phone server %s 停了: %v", listener.Addr(), err)
			}
		}(listener, &server)
	}
	return urls
}
