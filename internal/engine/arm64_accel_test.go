package engine

import (
	"runtime"
	"slices"
	"testing"
)

func TestARM64AccelProfiles(t *testing.T) {
	t.Setenv("VPHONE_TARGET_PAGE_BITS", "")
	t.Setenv("QEMU_TLB_UNSYNCED", "0")
	t.Setenv("SINAPIS_TCG_TB_SIZE", " 1024 ")
	apple, err := ARM64AppleGXF.TCG(ARM64TCGOptions{CPUs: 2})
	if err != nil || apple.CPUs != 2 || apple.Accel != "tcg,thread=multi,tb-size=1024" ||
		!slices.Contains(apple.Env, "VPHONE_TARGET_PAGE_BITS=14") || slices.Contains(apple.Env, "QEMU_TLB_UNSYNCED=2") {
		t.Fatalf("Apple profile: %+v, %v", apple, err)
	}
	generic, err := ARM64Generic.TCG(ARM64TCGOptions{CPUs: 2, TranslationThreads: 3, TBSizeMB: 768})
	if err != nil || generic.CPUs != 3 || generic.Accel != "tcg,thread=multi,tb-size=768" || len(generic.Env) != 0 {
		t.Fatalf("generic profile: %+v, %v", generic, err)
	}
	auto, err := ARM64Generic.TCG(ARM64TCGOptions{})
	if err != nil || auto.CPUs != RecommendedTranslationThreads(runtime.NumCPU()) {
		t.Fatalf("auto CPUs: %+v, %v", auto, err)
	}
	if _, err := ARM64AccelProfile("unknown").TCG(ARM64TCGOptions{}); err == nil {
		t.Fatal("accepted an unknown CPU profile")
	}
}
