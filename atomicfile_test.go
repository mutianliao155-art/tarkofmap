package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestWriteFileAtomic 覆盖三种情况：新写、覆盖、失败后不留 .tmp。
func TestWriteFileAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "x.json")

	// 1) 目标不存在时也能写（rename 到不存在的名字是合法的）。
	if err := writeFileAtomic(path, []byte(`{"a":1}`)); err != nil {
		t.Fatalf("新写失败：%v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读回失败：%v", err)
	}
	if string(got) != `{"a":1}` {
		t.Fatalf("内容不符：%q", got)
	}

	// 2) 覆盖：旧内容必须整份被顶掉，不能出现「旧的尾巴还在」。
	if err := writeFileAtomic(path, []byte(`{"a":2}`)); err != nil {
		t.Fatalf("覆盖失败：%v", err)
	}
	got, _ = os.ReadFile(path)
	if string(got) != `{"a":2}` {
		t.Fatalf("覆盖后内容不符：%q（直接 WriteFile 只截断不清空，长度变短时会留尾巴）", got)
	}

	// 3) 成功路径不能留下 .tmp。
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("成功后不该留 .tmp，实际 err=%v", err)
	}
}

// TestWriteFileAtomicTargetIsDir：写不进去的时候要清掉 .tmp 并返回错误。
//
// 用「目标是目录」制造稳定失败：os.Rename 把一个文件改名到一个**已存在的目录**上
// 在所有平台上都失败，不依赖权限模型（沙箱里 chmod 不一定生效）。
func TestWriteFileAtomicTargetIsDir(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "sub")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := writeFileAtomic(target, []byte("x")); err == nil {
		t.Fatal("目标是目录时 rename 应该失败")
	}
	// .tmp 必须被清掉；留着它既占位置又会干扰下一次写盘。
	if _, err := os.Stat(target + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("失败后 .tmp 应该被删掉，实际 err=%v", err)
	}
	// 目录本身不能被破坏。
	if fi, err := os.Stat(target); err != nil || !fi.IsDir() {
		t.Fatalf("失败后目标目录应完好，实际 fi=%v err=%v", fi, err)
	}
}

// TestWriteFileAtomicSurvivesOldContent：核心契约 —— 写失败时旧文件必须完好。
//
// 这才是换原子写的目的：直接 os.WriteFile 会先截断，一旦中途失败，旧数据就没了。
func TestWriteFileAtomicSurvivesOldContent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "keep.json")
	want := `{"keep":"旧内容不能丢"}`
	if err := writeFileAtomic(path, []byte(want)); err != nil {
		t.Fatal(err)
	}

	// 制造失败：把 .tmp 这个名字占成目录，于是 os.WriteFile(tmp) 直接失败。
	if err := os.Mkdir(path+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(path, []byte(`{"new":1}`)); err == nil {
		t.Fatal("tmp 路径被占时应该失败")
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("写失败之后旧文件应该还在：%v", err)
	}
	if string(got) != want {
		t.Fatalf("写失败不该改动旧内容，实际 %q", got)
	}
}
