package fetch

import (
	"context"
	"crypto/sha1"
	"fmt"
	"path/filepath"

	"mcspawner/internal/store"
)

// ClientGame downloads the game itself, as opposed to the server, which has the
// pictures of the blocks. It returns the file's path.
func ClientGame(ctx context.Context, s store.Store, id string, report Progress) (string, error) {
	jar := filepath.Join(s.VersionDir(id), "client.jar")
	unlock, err := LockVersion(ctx, id, func() {})
	if err != nil {
		return "", err
	}
	defer unlock()
	if exists(jar) {
		return jar, nil
	}
	u, err := versionURL(ctx, id)
	if err != nil {
		return "", err
	}
	var info versionInfo
	if err := getJSON(ctx, u, &info); err != nil {
		return "", err
	}
	c := info.Downloads.Client
	if c == nil {
		return "", fmt.Errorf("Minecraft %s has no game download", id)
	}
	return jar, download(ctx, c.URL, jar, sha1.New(), c.SHA1, "Downloading block pictures", report)
}
