package export

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"testing"

	"github.com/imex/internal/config"
)

// BenchmarkMergeShards measures the post-export merge pass on already-written
// shard files. Setup is excluded from the timer so the number reflects header,
// copy and footer work rather than fixture creation.
func BenchmarkMergeShards(b *testing.B) {
	const (
		shards     = 32
		shardBytes = 1 << 20
	)
	payload := bytes.Repeat([]byte("123,item-000001,12.34\n"), shardBytes/22+1)[:shardBytes]
	columns := []string{"id", "name", "amount"}

	for _, codec := range []string{config.CompressionNone, config.CompressionSnappy, config.CompressionZstd} {
		for _, threads := range []int{1, 4} {
			b.Run(fmt.Sprintf("%s/t%d", codec, threads), func(b *testing.B) {
				dir := b.TempDir()
				files := make([]string, shards)
				for i := range files {
					files[i] = fmt.Sprintf("%s/out.del.%s.%d", dir, testRunTag, i)
				}
				for i := 0; i < b.N; i++ {
					b.StopTimer()
					for _, f := range files {
						if err := os.WriteFile(f, payload, 0o644); err != nil {
							b.Fatal(err)
						}
					}
					cfg := config.NewExportConfig()
					cfg.Output = dir + "/out.del"
					cfg.Format = "del"
					cfg.Query = "SELECT * FROM users"
					cfg.Compress = codec
					cfg.Threads = threads
					e := &Exporter{config: cfg, sqlParser: NewSQLParser()}
					b.StartTimer()

					if err := e.mergeShardsToSum(files, columns, testRunTag); err != nil {
						b.Fatal(err)
					}
					if b.N == 1 {
						f, err := os.Open(cfg.Output)
						if err != nil {
							b.Fatal(err)
						}
						n, err := io.Copy(io.Discard, f)
						_ = f.Close()
						if err != nil {
							b.Fatal(err)
						}
						b.ReportMetric(float64(shards*shardBytes)/float64(n), "in/out")
					}
				}
			})
		}
	}
}
