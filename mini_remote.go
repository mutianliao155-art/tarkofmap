//go:build windows

package main

import (
	"strings"
	"syscall"
	"unsafe"
)

// 远程串流/远程桌面 会把屏幕"再捕获一次"发出去。WDA_EXCLUDEFROMCAPTURE 对这个链路同样生效，
// 于是小地图在串流画面上=不存在（本机物理屏却看得见）。这类环境里"真透明"没有意义，
// 直接退回实心深色面板，用户至少看得见地图。
var remoteViewerProcesses = []string{
	"gameviewerserver.exe",  // 网易 UU 远程 / GameViewer
	"gameviewerservice.exe", //
	"todesk.exe",            // ToDesk
	"todesk_service.exe",    //
	"sunloginclient.exe",    // 向日葵
	"sunloginremote.exe",    //
	"rustdesk.exe",          // RustDesk
	"parsec.exe",            //
	"anydesk.exe",           //
	"teamviewer.exe",        //
	"mstsc.exe",             // 微软远程桌面
}

const th32csSnapProcess = 0x00000002

var procCreateToolhelp32Snapshot = kernel32.NewProc("CreateToolhelp32Snapshot")
var procProcess32FirstW = kernel32.NewProc("Process32FirstW")
var procProcess32NextW = kernel32.NewProc("Process32NextW")

type processEntry32 struct {
	Size              uint32
	CntUsage          uint32
	ProcessID         uint32
	DefaultHeapID     uintptr
	ModuleID          uint32
	Threads           uint32
	ParentPID         uint32
	PriClassBase      int32
	Flags             uint32
	ExeFile           [260]uint16
}

// matchRemoteViewer 在给定进程名列表里找远程串流/远控客户端，返回命中的小写进程名。
//
// 单独抽成纯函数：没装串流软件的机器上 detectRemoteViewer 永远返回 false，
// 「匹配规则」本身就没有任何可断言的证据。抽出来以后大小写、首尾空白、未命中
// 都能用固定进程名集合确定性验证，而不用为了跑用例去装 ToDesk/向日葵。
func matchRemoteViewer(names []string) (string, bool) {
	for _, raw := range names {
		name := strings.ToLower(strings.TrimSpace(raw))
		if name == "" {
			continue
		}
		for _, want := range remoteViewerProcesses {
			if name == want {
				return name, true
			}
		}
	}
	return "", false
}

// detectRemoteViewer 扫一遍进程名，认出正在跑的远程串流/远控客户端。
func detectRemoteViewer() (string, bool) {
	snap, _, _ := procCreateToolhelp32Snapshot.Call(th32csSnapProcess, 0)
	if snap == 0 || snap == ^uintptr(0) {
		return "", false
	}
	defer procCloseHandle.Call(snap)

	var pe processEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	ok, _, firstErr := procProcess32FirstW.Call(snap, uintptr(unsafe.Pointer(&pe)))
	var names []string
	for ok != 0 {
		names = append(names, syscall.UTF16ToString(pe.ExeFile[:]))
		pe.Size = uint32(unsafe.Sizeof(pe))
		ok, _, _ = procProcess32NextW.Call(snap, uintptr(unsafe.Pointer(&pe)))
	}
	logEvent("detectRemoteViewer: scanned=%d firstOk=%v firstErr=%v", len(names), ok, firstErr)
	return matchRemoteViewer(names)
}
