package devdisk

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

type toolchains struct{}

func newToolchains() Provider { return toolchains{} }

func (toolchains) Area() Area {
	return Area{
		ID: "toolchains", Title: "Shared tools", Symbol: "wrench.and.screwdriver.fill",
		Description: "Stores that every project shares. Clean them with their own tool.",
	}
}

func (p toolchains) Scan(ctx context.Context, env *Env) ([]Item, error) {
	var items []Item
	for _, tool := range []struct{ path, title, hint, message string }{
		{"Library/pnpm", "pnpm store", "",
			"Do not run pnpm store prune. Projects hold APFS clones, so pnpm sees every package as unused."},
		{"go/pkg/mod", "Go module cache", "go clean -modcache", "Every Go project downloads into it."},
		{".npm", "npm cache", "npm cache clean --force", "Every npm project shares it."},
		{"Library/Containers/com.docker.docker", "Docker", "docker system df && docker system prune",
			"Holds images and volumes of every project. Check the usage before you prune."},
		{"Library/Developer", "Xcode and simulators", "xcrun simctl delete unavailable", "Apple tools own it."},
		{"Library/Caches/ms-playwright", "Playwright browsers", "", "Test browsers that several projects share."},
	} {
		item := placeItem(p.Area().ID, filepath.Join(env.Home, tool.path), tool.title)
		if _, err := os.Lstat(item.Path); os.IsNotExist(err) {
			continue
		}
		if _, err := measureItem(ctx, env.Sizes.measureDaily(env.Now), &item); err != nil {
			return nil, err
		}
		item.Hint = tool.hint
		item.note("shared", false, tool.message)
		items = append(items, item)
	}
	return items, nil
}

// Prune removes nothing: every item in this area is kept.
func (toolchains) Prune(_ context.Context, _ *Env, item Item) (int64, error) {
	return 0, fmt.Errorf("remove %s: %w", item.Path, ErrChanged)
}
