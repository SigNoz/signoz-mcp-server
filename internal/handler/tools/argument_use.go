package tools

import (
	"context"
	"maps"
	"slices"
	"sync"
)

type argumentUseKey struct{}

type argumentUse struct {
	mu      sync.Mutex
	handled map[string]struct{}
}

func withArgumentUse(ctx context.Context) (context.Context, *argumentUse) {
	use := &argumentUse{handled: make(map[string]struct{})}
	return context.WithValue(ctx, argumentUseKey{}, use), use
}

// Mark undeclared top-level keys where the handler reads them, forwards them,
// or discards expected copies. Marking them at registration would hide unused inputs.
func markArgumentsHandled(ctx context.Context, names ...string) {
	use, _ := ctx.Value(argumentUseKey{}).(*argumentUse)
	if use == nil {
		return
	}
	use.mu.Lock()
	defer use.mu.Unlock()
	for _, name := range names {
		use.handled[name] = struct{}{}
	}
}

func markForwardedArguments(ctx context.Context, body map[string]any) {
	markArgumentsHandled(ctx, slices.Collect(maps.Keys(body))...)
}

func (use *argumentUse) unhandled(undeclared []string) []string {
	if use == nil {
		return nil
	}
	use.mu.Lock()
	defer use.mu.Unlock()
	var ignored []string
	for _, name := range undeclared {
		if _, handled := use.handled[name]; !handled {
			ignored = append(ignored, name)
		}
	}
	return ignored
}
