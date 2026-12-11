package main

// url.txt：记下这次实际监听在哪个地址，外加一个固定的首选端口。
// 端口固定下来以后，重启程序网页地址不变，收藏夹和桌面快捷方式都能直接再打开。
import (
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const defaultPort = "8787"

// preferredPort 里写的端口优先；没写就用 defaultPort。
func preferredPort() string {
	if data, err := os.ReadFile(filepath.Join(exeFolder, "port.txt")); err == nil {
		if p := strings.TrimSpace(strings.TrimPrefix(string(data), "\uFEFF")); p != "" {
			return p
		}
	}
	return defaultPort
}

// listenLocal 先试固定端口，被别的程序占了就用系统分配的随机端口。
func listenLocal() (net.Listener, error) {
	if ln, err := net.Listen("tcp4", "127.0.0.1:"+preferredPort()); err == nil {
		return ln, nil
	}
	return net.Listen("tcp4", "127.0.0.1:0")
}

func urlFilePath() string {
	return filepath.Join(exeFolder, "url.txt")
}

func writeURLFile(url string) {
	// 原子写：savedURL 在"已经有一份在跑、但窗口叫不出来"时是唯一兜底地址，
	// 半截内容会让 probeURL 直接失败、退化成"已经在运行"的弹窗。
	_ = writeFileAtomic(urlFilePath(), []byte(url+"\n"))
}

// savedURL 读上次写下的地址；读不到、或者内容不是本机回环地址，都返回空串。
func savedURL() string {
	data, err := os.ReadFile(urlFilePath())
	if err != nil {
		return ""
	}
	return validatedLocalURL(string(data))
}

// validatedLocalURL 只认 `http://127.0.0.1:<port>…` 这种形状。
//
// 为什么必须校验：url.txt 是程序目录下一个纯文本文件，谁都能改。openBookmark()
// 会把它直接交给 rundll32 的 FileProtocolHandler —— 内容被改成 https://某站 之后，
// 双击程序就变成「浏览器被导向外部页面」，而且全程没有任何提示。
// 这里只放行 writeURLFile 那一侧真正会写的形状：listenLocal 永远绑 127.0.0.1。
// 除了前缀，再用 url.Parse 复核 Host —— 只做 HasPrefix 挡不住
// "http://127.0.0.1:8787@evil.com/" 这种把真正主机藏在 userinfo 后面的写法。
func validatedLocalURL(raw string) string {
	value := strings.TrimSpace(raw)
	if !strings.HasPrefix(value, "http://127.0.0.1:") {
		return ""
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "http" || parsed.Hostname() != "127.0.0.1" || parsed.User != nil {
		return ""
	}
	if n, err := strconv.Atoi(parsed.Port()); err != nil || n <= 0 || n > 65535 {
		return ""
	}
	return value
}

// openBookmark 在已经有一份在跑、但窗口叫不出来时，用浏览器打开上次的地址。
func openBookmark() {
	url := savedURL()
	if url == "" {
		return
	}
	_ = hideWindow(exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", url)).Start()
}

// probeURL 看这个地址上还有没有程序在应答。
func probeURL(url string) bool {
	client := http.Client{Timeout: 800 * time.Millisecond}
	resp, err := client.Get(strings.TrimSuffix(url, "/") + "/position")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode < 400
}
