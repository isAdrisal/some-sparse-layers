package gcode

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func loadFixture(b *testing.B, relPath string) []byte {
	b.Helper()
	p := filepath.Join("..", "..", "testdata", relPath)
	data, err := os.ReadFile(p)
	if err != nil {
		b.Fatalf("read fixture %s: %v", p, err)
	}
	return data
}

func measureLiveHeapMB(fn func() []byte) float64 {
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	out := fn()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(out)
	if after.HeapAlloc > before.HeapAlloc {
		return float64(after.HeapAlloc-before.HeapAlloc) / (1024 * 1024)
	}
	return 0
}

func BenchmarkProcess_RealNoSparse(b *testing.B) {
	data := loadFixture(b, "prime-tower-test/prime-tower-test_PLA_1h6m_no_sparse_layers.gcode")
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()

	var out []byte
	for i := 0; i < b.N; i++ {
		var changed bool
		var err error
		out, changed, err = Process(data)
		if err != nil || !changed {
			b.Fatalf("Process failed: changed=%v err=%v", changed, err)
		}
	}
	b.StopTimer()
	runtime.KeepAlive(out)

	liveMB := measureLiveHeapMB(func() []byte {
		res, _, _ := Process(data)
		return res
	})
	b.ReportMetric(liveMB, "live-MB")
}

func BenchmarkProcess_RealDefaultNoOp(b *testing.B) {
	data := loadFixture(b, "prime-tower-test/prime-tower-test_PLA_1h10m_default.gcode")
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		_, changed, err := Process(data)
		if err != nil || changed {
			b.Fatalf("Process no-op failed: changed=%v err=%v", changed, err)
		}
	}
	b.StopTimer()

	liveMB := measureLiveHeapMB(func() []byte {
		res, _, _ := Process(data)
		return res
	})
	b.ReportMetric(liveMB, "live-MB")
}

func BenchmarkProcess_IdempotentNoOp(b *testing.B) {
	raw := loadFixture(b, "prime-tower-test/prime-tower-test_PLA_1h6m_no_sparse_layers.gcode")
	transformed, changed, err := Process(raw)
	if err != nil || !changed {
		b.Fatalf("setup Process failed: changed=%v err=%v", changed, err)
	}

	b.SetBytes(int64(len(transformed)))
	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		_, ch, err := Process(transformed)
		if err != nil || ch {
			b.Fatalf("idempotent Process failed: changed=%v err=%v", ch, err)
		}
	}
	b.StopTimer()

	liveMB := measureLiveHeapMB(func() []byte {
		res, _, _ := Process(transformed)
		return res
	})
	b.ReportMetric(liveMB, "live-MB")
}
