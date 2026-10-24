package timeouts

import "sync/atomic"

// Provider exposes the current timeout values to runtime consumers.
type Provider struct {
	current atomic.Pointer[Values]
}

func NewProvider(values Values) *Provider {
	provider := &Provider{}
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
}
