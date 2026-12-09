package main

import "os"

// writeFileAtomic 原子落盘：先写 <path>.tmp，再 os.Rename 顶掉目标。
//
// 为什么不能直接 os.WriteFile：它只做「打开（截断）→ 写」两步，中途崩了/断电/被杀进程，
// 目标文件就剩半截 JSON。这些文件（tasks-selected.json / layers.json / hideout-levels.json）
// 全都是启动时直接读的，半截 JSON 一律解析失败 → 静默退回默认值，用户看到的是
// 「我的进度没了」「图层开关全复原了」，而且没有任何报错。
// rename 在同一个卷上是原子的，读的人只会看到旧版或新版，不会看到中间态。
//
// 失败时要把 .tmp 删掉：留着它既占位置，也会让下一次写盘多一个残留文件
// （.gitignore 里 *.tmp 是被忽略的，所以肉眼还看不出来）。
func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
