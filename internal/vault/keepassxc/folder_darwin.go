package keepassxc

import (
	"context"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/vault/child"
)

// socketFolder is the user's temporary folder as the system knows it. TMPDIR
// may say something else, or nothing in a cron job.
var socketFolder = sync.OnceValue(func() string {
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	out, err := child.Run(ctx, "/usr/bin/getconf", []string{"DARWIN_USER_TEMP_DIR"}, nil, nil)
	if dir := strings.TrimSpace(string(out)); err == nil && dir != "" {
		return dir
	}
	return os.TempDir()
})
