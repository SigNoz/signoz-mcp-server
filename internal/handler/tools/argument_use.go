package tools

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
)

type argumentUseKey struct{}

type argumentUse struct {
	mu      sync.Mutex
	handled map[string]string // An alias maps to its replacement. Other handled keys map to "".
}

func withArgumentUse(ctx context.Context) (context.Context, *argumentUse) {
	use := &argumentUse{handled: make(map[string]string)}
	return context.WithValue(ctx, argumentUseKey{}, use), use
}

// Mark undeclared top-level keys where the handler reads them, forwards them,
// or discards expected copies. Marking them at registration would hide unused inputs.
func markArgumentsHandled(ctx context.Context, names ...string) {
	recordArgumentUse(ctx, "", names...)
}

func markAliasUsed(ctx context.Context, alias, primary string) {
	recordArgumentUse(ctx, primary, alias)
}

func recordArgumentUse(ctx context.Context, primary string, names ...string) {
	use, _ := ctx.Value(argumentUseKey{}).(*argumentUse)
	if use == nil {
		return
	}
	use.mu.Lock()
	defer use.mu.Unlock()
	for _, name := range names {
		use.handled[name] = primary
	}
}

func markForwardedArguments(ctx context.Context, body map[string]any) {
	markArgumentsHandled(ctx, slices.Collect(maps.Keys(body))...)
}

func (use *argumentUse) appendNotices(notices, undeclared []string, readOnly bool) []string {
	if use == nil {
		return notices
	}
	use.mu.Lock()
	defer use.mu.Unlock()
	var ignored, replacements []string
	for _, name := range undeclared {
		if primary, handled := use.handled[name]; !handled {
			ignored = append(ignored, name)
		} else if primary != "" {
			replacements = append(replacements, fmt.Sprintf("%q with %q", name, primary))
		}
	}
	if len(ignored) > 0 {
		notices = append(notices, ignoredArgumentsNotice(ignored, readOnly))
	}
	if len(replacements) > 0 {
		notices = append(notices, "[WARNING] Replace "+joinList(replacements)+" in all future calls. Do not retry this call just to rename arguments.")
	}
	return notices
}
