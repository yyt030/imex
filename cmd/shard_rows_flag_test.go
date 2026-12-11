package cmd

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/imex/internal/common"
)

// TestShardRowsAliasContract pins the --min-parallel-rows → --shard-rows
// rename: the old name is hidden from help but still writes through to the
// same field, and passing both is a usage error rather than "last one wins".
func TestShardRowsAliasContract(t *testing.T) {
	t.Run("old name hidden from help, new name registered", func(t *testing.T) {
		newName := exportCmd.Flags().Lookup("shard-rows")
		oldName := exportCmd.Flags().Lookup("min-parallel-rows")
		if newName == nil {
			t.Fatal("--shard-rows flag is not registered")
		}
		if oldName == nil {
			t.Fatal("deprecated --min-parallel-rows flag is not registered")
		}
		if !oldName.Hidden || oldName.Deprecated == "" {
			t.Error("deprecated --min-parallel-rows must be hidden and carry a deprecation message")
		}
	})

	t.Run("alias writes through to ShardRows", func(t *testing.T) {
		*exportCfg = *newExportConfigForTest()
		resetChangedFlags(exportCmd, importCmd, rootCmd)
		if err := exportCmd.Flags().Parse([]string{"--min-parallel-rows", "800000"}); err != nil {
			t.Fatalf("parse deprecated alias: %v", err)
		}
		if exportCfg.ShardRows != 800000 {
			t.Errorf("alias did not set ShardRows: got %d, want 800000", exportCfg.ShardRows)
		}
	})

	t.Run("both names rejected", func(t *testing.T) {
		c := &cobra.Command{}
		c.Flags().Int64("shard-rows", 0, "")
		c.Flags().Int64("min-parallel-rows", 0, "")
		_ = c.Flags().Set("shard-rows", "500000")
		_ = c.Flags().Set("min-parallel-rows", "800000")
		err := validateShardRowsAliasConflict(c)
		if err == nil || !common.IsUsageError(err) {
			t.Fatalf("both names must be a usage error, got %v", err)
		}
		if !strings.Contains(err.Error(), "--shard-rows") || !strings.Contains(err.Error(), "--min-parallel-rows") {
			t.Errorf("error %q must name both conflicting flags", err)
		}
		_ = c.Flags().Set("min-parallel-rows", "0") // Changed stays true; need a fresh command
		fresh := &cobra.Command{}
		fresh.Flags().Int64("shard-rows", 0, "")
		fresh.Flags().Int64("min-parallel-rows", 0, "")
		_ = fresh.Flags().Set("shard-rows", "500000")
		if err := validateShardRowsAliasConflict(fresh); err != nil {
			t.Errorf("only --shard-rows set must be accepted, got %v", err)
		}
	})
}
