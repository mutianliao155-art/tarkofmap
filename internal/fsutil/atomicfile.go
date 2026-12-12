package fsutil

import (
	"os"
	"strconv"
	"sync/atomic"
	"time"
)

// WriteFileAtomic 原子落盘：先写一个**唯一名字**的临时文件，再 os.Rename 顶掉目标。
//
// 为什么不能直接 os.WriteFile：它只做「打开（截断）→ 写」两步，中途崩了/断电/被杀进程，
// 目标文件就剩半截 JSON。这些文件（tasks-selected.json / layers.json / hideout-levels.json）
// 全都是启动时直接读的，半截 JSON 一律解析失败 → 静默退回默认值，用户看到的是
// 「我的进度没了」「图层开关全复原了」，而且没有任何报错。
// rename 在同一个卷上是原子的，读的人只会看到旧版或新版，不会看到中间态。
//
// 临时文件名必须唯一（v1.2.87 起）：
// 以前固定写 `<path>.tmp`，而 tasks-selected.json 有 5 个写者（网页 POST / 前置补完成 /
// 日志同步 / 代次清理 / 后台截图同步）。两个写者同时进来时，A 写的 .tmp 会被 B 的
// WriteFile 截断，A 的 rename 就把**别人写了一半的内容**顶成了正式文件 —— 目标文件是
// 合法 JSON 但内容是错的，比半截 JSON 更难发现。名字里带 pid + 进程内自增序号，
// 同纳秒也不会撞（os.Getpid + atomic 序号是唯一确定的）。
//
// 失败时要把临时文件删掉：留着它既占位置，也会让下一次写盘多一个残留文件
// （.gitignore 里 *.tmp 是被忽略的，所以肉眼还看不出来）。
func WriteFileAtomic(path string, data []byte) error {
	return writeFileAtomicOpt(path, data, true)
}

// WriteFileAtomicNoSync 是不带 fsync 的变体：写盘路径和上面完全一样，只是不调 f.Sync()。
//
// 为什么要有：mini-window.json 在拖动窗口时每秒要写十几次，每次 fsync 都要等磁盘，
// 拖动就会一顿一顿的。它丢的只是「最后一次位置」—— 断电后窗口回到上一个位置，
// 用户顶多手动挪一下，不值得为它付同步写盘的代价。进度类文件（tasks-selected.json /
// phone-loot.json）绝不能用这个变体。
func WriteFileAtomicNoSync(path string, data []byte) error {
	return writeFileAtomicOpt(path, data, false)
}

// atomicSeq 是进程内的写盘序号，和 pid 一起拼出唯一临时文件名。
var atomicSeq atomic.Uint64

// atomicTempPath 生成这一次写盘专用的临时文件名。
func atomicTempPath(path string) string {
	seq := atomicSeq.Add(1)
	return path + ".tmp." + strconv.Itoa(os.Getpid()) + "." + strconv.FormatUint(seq, 36)
}

// atomicRenameRetries / atomicRenameDelay：Windows 上目标文件被杀毒软件、索引服务或
// 另一个进程短暂打开时，MoveFileEx 会返回 ERROR_ACCESS_DENIED / ERROR_SHARING_VIOLATION，
// 几十毫秒后再试基本就成功了。重试 3 次 × 20ms，失败才真的报错。
const (
	atomicRenameRetries = 3
	atomicRenameDelay   = 20 * time.Millisecond
)

// writeFileAtomicOpt 是上面两个入口的共同实现。sync 决定要不要 fsync。
func writeFileAtomicOpt(path string, data []byte, sync bool) error {
	tmp := atomicTempPath(path)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil && sync {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	var renameErr error
	for attempt := 0; attempt < atomicRenameRetries; attempt++ {
		if attempt > 0 {
			time.Sleep(atomicRenameDelay)
		}
		if renameErr = os.Rename(tmp, path); renameErr == nil {
			return nil
		}
	}
	os.Remove(tmp)
	return renameErr
}
