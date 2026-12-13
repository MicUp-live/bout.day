package contracts

import (
	"os"
	"strings"
	"testing"
)

func TestDeployPublishesNewChunksBeforeReplacingShellAndRetainsOldChunks(t *testing.T) {
	deploy, err := os.ReadFile("../../mise-tasks/infra/deploy")
	must(t, err)

	const assetSync = `aws s3 sync web/dist/assets "s3://$bucket/assets"`
	const shellSync = `aws s3 sync web/dist "s3://$bucket"`
	var assets, shell string
	assetIndex, shellIndex := -1, -1
	for index, line := range strings.Split(string(deploy), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, assetSync):
			assets, assetIndex = line, index
		case strings.HasPrefix(line, shellSync):
			shell, shellIndex = line, index
		}
	}
	if assetIndex < 0 || strings.Contains(assets, "--delete") {
		t.Fatalf("hashed assets must be published without --delete, got %q", assets)
	}
	if shellIndex <= assetIndex || !strings.Contains(shell, "--delete") || !strings.Contains(shell, `--exclude "assets/*"`) {
		t.Fatalf("the shell sync must follow the asset upload and retain historical chunks, got assets %q and shell %q", assets, shell)
	}
}
