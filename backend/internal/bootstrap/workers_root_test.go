package bootstrap

import (
	"os"
	"path/filepath"
	"testing"
)

// TestResolveWorkersRoot_EmptyFallsBackToHome 空配置必须回落 <BMA_HOME>/workers，
// **不能**回落进程 cwd —— 这是 S1 的硬要求（专用区必须在安装目录下，
// 否则换个启动目录就找不回 Worker 的目录）。
func TestResolveWorkersRoot_EmptyFallsBackToHome(t *testing.T) {
	for _, in := range []string{"", "   ", "\t"} {
		home := fakeHome(t)
		got, err := resolveWorkersRoot(in)
		if err != nil {
			t.Fatalf("value %q: %v", in, err)
		}
		want := filepath.Join(home, DefaultWorkersRootName)
		if got != want {
			t.Errorf("value %q: 空配置应回落 %s，got %s", in, want, got)
		}
		if st, err := os.Stat(got); err != nil || !st.IsDir() {
			t.Errorf("value %q: 专用区应已创建: %v", in, err)
		}
	}
}

// TestResolveWorkersRoot_Relative 相对路径按 BMA_HOME 解析（多层也递归创建）。
func TestResolveWorkersRoot_Relative(t *testing.T) {
	home := fakeHome(t)
	got, err := resolveWorkersRoot("custom/workers")
	if err != nil {
		t.Fatalf("resolveWorkersRoot: %v", err)
	}
	want := filepath.Join(home, "custom", "workers")
	if got != want {
		t.Errorf("相对路径应拼到 BMA_HOME 下: want %s, got %s", want, got)
	}
	if st, err := os.Stat(got); err != nil || !st.IsDir() {
		t.Errorf("多层相对路径应递归创建: %v", err)
	}
}

// TestResolveWorkersRoot_Absolute 绝对路径原样使用。
func TestResolveWorkersRoot_Absolute(t *testing.T) {
	fakeHome(t)
	abs := t.TempDir()
	got, err := resolveWorkersRoot(abs)
	if err != nil {
		t.Fatalf("resolveWorkersRoot: %v", err)
	}
	if filepath.Clean(got) != filepath.Clean(abs) {
		t.Errorf("绝对路径应原样使用: want %s, got %s", abs, got)
	}
}

// TestResolveWorkersRoot_AbsoluteWithoutHome 绝对路径不依赖 BMA_HOME ——
// 安装目录不可解析时仍应成功（一个无关环境变量不该挡住启动）。
func TestResolveWorkersRoot_AbsoluteWithoutHome(t *testing.T) {
	t.Setenv("BMA_HOME", filepath.Join(t.TempDir(), "not-a-home"))
	abs := t.TempDir()
	got, err := resolveWorkersRoot(abs)
	if err != nil {
		t.Fatalf("绝对路径不该受 BMA_HOME 影响: %v", err)
	}
	if filepath.Clean(got) != filepath.Clean(abs) {
		t.Errorf("want %s, got %s", abs, got)
	}
}

// TestResolveWorkersRoot_RelativeWithoutHome 相对路径（含空）必须依赖 BMA_HOME：
// 解析不出来就报错，绝不静默落到别处。
func TestResolveWorkersRoot_RelativeWithoutHome(t *testing.T) {
	t.Setenv("BMA_HOME", filepath.Join(t.TempDir(), "not-a-home"))
	if _, err := resolveWorkersRoot("workers"); err == nil {
		t.Error("BMA_HOME 不可解析时相对路径应报错")
	}
}
