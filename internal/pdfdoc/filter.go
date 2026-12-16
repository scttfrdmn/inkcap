package pdfdoc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/scttfrdmn/canvas"
	"github.com/scttfrdmn/inkcap/internal/config"
)

// Diagram filters ([filters] in the user config) turn a fenced block into a
// figure by piping its source to an external command that prints SVG. inkcap
// itself stays pure Go; the tools are the user's choice and the user's install.
var (
	filterTimeout  = 30 * time.Second
	filterCacheDir = func() string {
		d, err := os.UserCacheDir()
		if err != nil {
			return ""
		}
		return filepath.Join(d, "inkcap", "filters")
	}
)

// runFilter returns the figure command draws for src. Output is cached by a
// hash of the command and the source, so re-renders (and -watch) don't run
// the tool again for an unchanged diagram.
func (b *builder) runFilter(command, src string) (*canvas.Canvas, error) {
	sum := sha256.Sum256([]byte(command + "\x00" + src))
	name := hex.EncodeToString(sum[:]) + ".svg"
	dir := filterCacheDir()
	if dir != "" {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
			if c, err := b.parseSVG(bytes.NewReader(data)); err == nil {
				return c, nil
			}
		}
	}

	words, err := config.SplitCommand(command)
	if err != nil {
		return nil, err
	}
	if len(words) == 0 {
		return nil, errors.New("empty command")
	}
	ctx, cancel := context.WithTimeout(context.Background(), filterTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, words[0], words[1:]...)
	cmd.Dir = b.base // a diagram may refer to files next to the document
	cmd.Stdin = strings.NewReader(src)
	var out bytes.Buffer
	stderr := &capped{max: 4096}
	cmd.Stdout, cmd.Stderr = &out, stderr
	cmd.WaitDelay = 2 * time.Second // don't hang on a grandchild holding stdout
	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("timed out after %v", filterTimeout)
		}
		if msg := firstLine(stderr.String()); msg != "" {
			return nil, fmt.Errorf("%v: %s", err, msg)
		}
		return nil, err
	}
	c, err := b.parseSVG(bytes.NewReader(out.Bytes()))
	if err != nil {
		return nil, fmt.Errorf("its output is not usable SVG: %v", err)
	}
	if dir != "" {
		cacheWrite(dir, name, out.Bytes()) // best effort: a read-only cache just means no cache
	}
	return c, nil
}

// cacheWrite stores data atomically, so a concurrent render never reads half
// a file.
func cacheWrite(dir, name string, data []byte) {
	if os.MkdirAll(dir, 0o755) != nil {
		return
	}
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return
	}
	_, werr := f.Write(data)
	if cerr := f.Close(); werr != nil || cerr != nil {
		os.Remove(f.Name())
		return
	}
	if os.Rename(f.Name(), filepath.Join(dir, name)) != nil {
		os.Remove(f.Name())
	}
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	return s
}

// capped keeps the first max bytes written to it and discards the rest.
type capped struct {
	bytes.Buffer
	max int
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.Len(); room > 0 {
		c.Buffer.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}
