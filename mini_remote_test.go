//go:build windows

package main

import "testing"

// 人工核对用：在装有远程串流的机器上应打印出发现的进程名。
func TestDetectRemoteViewer(t *testing.T) {
	name, ok := detectRemoteViewer()
	t.Logf("detectRemoteViewer -> name=%q ok=%v", name, ok)
	if !ok {
		t.Logf("（本机没有在跑的远程串流，属正常）")
	}
}
