package arena

import "fmt"

// coreArena hides optional capabilities. Without it every HTTP adapter would
// satisfy Informer just by having a Buy method, and a caller type-asserting for
// paid information would be told yes on a platform that never sells any.
type coreArena struct{ Arena }

// Open builds the adapter for a validated config. There is no registry and no
// plugin loading: three mechanisms are a switch, and a switch is reviewable.
func Open(cfg Config) (Arena, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	switch cfg.Kind {
	case KindHTTP:
		adapter, err := NewHTTP(cfg)
		if err != nil {
			return nil, err
		}
		if cfg.Hint == nil {
			return coreArena{adapter}, nil
		}
		return adapter, nil
	case KindFile:
		return NewFile(cfg)
	case KindStatic:
		return NewStatic(cfg)
	default:
		return nil, fmt.Errorf("arena: unknown kind %q", cfg.Kind)
	}
}
