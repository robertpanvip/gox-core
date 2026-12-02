package probe

import (
	"strings"
	"testing"
)

func TestStrictModeDisabledByDefault(t *testing.T) {
	t.Setenv(strictEnv, "")
	if StrictModeEnabled() {
		t.Fatal("空环境变量不应开启严格模式")
	}
	// 非严格模式下即使全 Skip 也通过（但报告层仍须区分状态）。
	if err := VerifyGPU(GPURequirements{Backend: "x"}); err != nil {
		t.Fatalf("非严格模式不应失败: %v", err)
	}
}

func TestStrictModeEnabledValues(t *testing.T) {
	for _, v := range []string{"1", "true", "TRUE", "yes", " Yes "} {
		t.Setenv(strictEnv, v)
		if !StrictModeEnabled() {
			t.Fatalf("%q 应开启严格模式", v)
		}
	}
}

func TestVerifyGPUAllSkipFails(t *testing.T) {
	t.Setenv(strictEnv, "1")
	err := VerifyGPU(GPURequirements{
		AdapterAvailable: true, Readback: true, RealAppLoaded: true,
		RealAppAsserts: 5, TotalTests: 3, SkippedTests: 3, Backend: "rust-gpu",
	})
	if err == nil {
		t.Fatal("全部用例被 Skip 却通过了严格模式")
	}
	if !strings.Contains(err.Error(), "Skip") {
		t.Fatalf("错误未点名 Skip: %v", err)
	}
}

func TestVerifyGPUNoAdapterFails(t *testing.T) {
	t.Setenv(strictEnv, "1")
	err := VerifyGPU(GPURequirements{
		Readback: true, RealAppLoaded: true, RealAppAsserts: 5,
		TotalTests: 3, Backend: "rust-gpu",
	})
	if err == nil || !strings.Contains(err.Error(), "adapter") {
		t.Fatalf("无 adapter 应失败并点名 adapter: %v", err)
	}
}

func TestVerifyGPUFullPass(t *testing.T) {
	t.Setenv(strictEnv, "1")
	err := VerifyGPU(GPURequirements{
		AdapterAvailable: true, Readback: true, RealAppLoaded: true,
		RealAppAsserts: 12, TotalTests: 4, SkippedTests: 0, Backend: "rust-gpu",
	})
	if err != nil {
		t.Fatalf("完整 GPU 会话应通过严格模式: %v", err)
	}
}
