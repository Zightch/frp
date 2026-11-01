package timeouts

import "sync/atomic"

// Provider exposes the current timeout values to runtime consumers.
type Provider struct {
	current atomic.Pointer[Values]
	updates chan struct{}
}

func NewProvider(values Values) *Provider {
	provider := &Provider{updates: make(chan struct{}, 1)}
	provider.Store(values)
	return provider
}

func (p *Provider) Current() Values {
	if p == nil {
		return Defaults()
	}
	values := p.current.Load()
	if values == nil {
		return Defaults()
	}
	return *values
}

func (p *Provider) Store(values Values) {
	if p == nil {
		return
	}
	copied := values
	p.current.Store(&copied)
	if p.updates != nil {
		select {
		case p.updates <- struct{}{}:
		default:
		}
	}
}

// Updates signals that the timeout values changed, so long-running timers can
// re-arm with the new interval immediately instead of after the current wait.
func (p *Provider) Updates() <-chan struct{} {
	if p == nil {
		return nil
	}
	return p.updates
}
