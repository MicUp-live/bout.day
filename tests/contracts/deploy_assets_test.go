package contracts

import (
	"os"
	"strings"
	"testing"
)

func TestDeployPublishesNewChunksBeforeReplacingShellAndRetainsOldChunks(t *testing.T) {
	deploy, err := os.ReadFile("../../mise-tasks/infra/deploy")
	must(t, err)

	_, afterAssets, found := strings.Cut(string(deploy), "\n"+`aws s3 sync web/dist/assets "s3://$bucket/assets"`+"\n")
	if !found {
		t.Fatal("hashed assets must be published without --delete")
	}
	shell, _, _ := strings.Cut(afterAssets, "\n")
	if !strings.HasPrefix(shell, `aws s3 sync web/dist "s3://$bucket"`) ||
		!strings.Contains(shell, "--delete") || !strings.Contains(shell, `--exclude "assets/*"`) {
		t.Fatalf("the shell sync must follow the asset upload and retain historical chunks, got %q", shell)
	}
}
