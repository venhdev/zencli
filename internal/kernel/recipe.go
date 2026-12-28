package kernel

import (
	"context"
	"fmt"
	"time"

	"github.com/venhdev/zencli/internal/catalog"
	"github.com/venhdev/zencli/internal/manifest"
)

// Recipe implements multi-step system tool lifecycle operations.
type Recipe interface {
	Install(ctx context.Context, m *Manager, tool catalog.Tool) error
	Update(ctx context.Context, m *Manager, tool catalog.Tool) error
	Remove(ctx context.Context, m *Manager, tool catalog.Tool) error
}

type recipeEntry struct {
	recipe    Recipe
	platforms map[string]bool
}

var recipeRegistry = map[string]recipeEntry{
	"docker-engine": {
		recipe:    dockerEngineRecipe{},
		platforms: map[string]bool{"linux": true},
	},
}

type stepResult int

const (
	stepDone stepResult = iota
	stepSkipped
)

type recipeStep struct {
	Label string
	Run   func(ctx context.Context, m *Manager) (stepResult, error)
}

func lookupRecipe(tool catalog.Tool) (Recipe, error) {
	if tool.Pkg == "" {
		return nil, fmt.Errorf("recipe provider requires pkg (recipe id) for %s", tool.Cmd)
	}
	entry, ok := recipeRegistry[tool.Pkg]
	if !ok {
		return nil, fmt.Errorf("unknown recipe %q for %s", tool.Pkg, tool.Cmd)
	}
	if len(entry.platforms) > 0 && !entry.platforms[tool.Platform] {
		return nil, fmt.Errorf("recipe %q does not support platform %q", tool.Pkg, tool.Platform)
	}
	return entry.recipe, nil
}

func (m *Manager) withRecipe(ctx context.Context, action string, tool catalog.Tool, fn func(Recipe) error) error {
	r, err := lookupRecipe(tool)
	if err != nil {
		return err
	}
	if err := m.ensureSudo(ctx); err != nil {
		return err
	}
	closeLog := m.attachStepLog(action, tool.Cmd)
	defer closeLog()
	return fn(r)
}

func (m *Manager) installRecipe(ctx context.Context, tool catalog.Tool) error {
	if err := m.withRecipe(ctx, "install", tool, func(r Recipe) error {
		return r.Install(ctx, m, tool)
	}); err != nil {
		return err
	}
	probe, err := m.verifyInstalled(ctx, tool)
	if err != nil {
		return err
	}
	return m.recordInstalled(tool, probe, "system")
}

func (m *Manager) updateRecipe(ctx context.Context, tool catalog.Tool) error {
	if err := m.withRecipe(ctx, "update", tool, func(r Recipe) error {
		return r.Update(ctx, m, tool)
	}); err != nil {
		return err
	}
	probe, err := m.verifyInstalled(ctx, tool)
	if err != nil {
		return err
	}
	return m.recordInstalled(tool, probe, "system")
}

func (m *Manager) removeRecipe(ctx context.Context, tool catalog.Tool) error {
	if err := m.withRecipe(ctx, "remove", tool, func(r Recipe) error {
		return r.Remove(ctx, m, tool)
	}); err != nil {
		return err
	}
	data, err := m.loadData()
	if err != nil {
		return err
	}
	manifest.Remove(data, tool.Cmd)
	return m.saveData(data)
}

func (m *Manager) runRecipeSteps(ctx context.Context, recipeName string, steps []recipeStep) error {
	total := len(steps)
	m.printf("[recipe] %s (%d steps)\n", recipeName, total)
	for i, step := range steps {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("recipe %s aborted before step %d/%d (%s): %w", recipeName, i+1, total, step.Label, err)
		}
		m.printf("[%d/%d] %s...\n", i+1, total, step.Label)
		start := timeNow()
		res, err := step.Run(ctx, m)
		elapsed := timeNow().Sub(start).Round(100 * time.Millisecond)
		if err != nil {
			m.printf("  ✗ %s failed (%s): %v\n", step.Label, elapsed, err)
			return fmt.Errorf("recipe %s step %d/%d (%s): %w", recipeName, i+1, total, step.Label, err)
		}
		if res == stepSkipped {
			m.printf("  ⊘ %s (skipped)\n", step.Label)
		} else {
			m.printf("  ✓ %s (%s)\n", step.Label, elapsed)
		}
	}
	return nil
}
