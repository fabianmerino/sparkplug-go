package alarms

import (
	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
)

// Publisher feeds every metric update to the engine and passes it on.
type Publisher struct {
	ports.Sealed
	next   ports.MetricsPublisher
	engine *Engine
}

// NewPublisher wraps next.
func NewPublisher(next ports.MetricsPublisher, e *Engine) *Publisher {
	return &Publisher{next: next, engine: e}
}

func (p *Publisher) PublishNodeUpdate(n *domain.Node) error { return p.next.PublishNodeUpdate(n) }
func (p *Publisher) PublishDeviceUpdate(d *domain.Device) error {
	return p.next.PublishDeviceUpdate(d)
}
func (p *Publisher) PublishMetricUpdate(m *domain.Metric) error {
	p.engine.Evaluate(m)
	return p.next.PublishMetricUpdate(m)
}
func (p *Publisher) PublishCommandResult(ok bool, msg string) error {
	return p.next.PublishCommandResult(ok, msg)
}
