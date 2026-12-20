package desktop

import (
	"context"
	"errors"
	"time"

	"manifold/internal/computeruse/controller"
)

// ComputerUse exposes local, approval-gated desktop operations to the main window.
type ComputerUse struct{ d *controller.Desktop }

func NewComputerUse(d *controller.Desktop) *ComputerUse { return &ComputerUse{d: d} }

var errDesktopDisabled = errors.New("desktop control disabled")

func (b *ComputerUse) Status(chat string) controller.Status {
	if b.d == nil {
		return controller.Status{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return b.d.Status(ctx, chat)
}

func (b *ComputerUse) StartDesktop(chat, request, route string, model bool) error {
	if b.d == nil {
		return errDesktopDisabled
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return b.d.StartDesktop(ctx, chat, request, route, model)
}

func (b *ComputerUse) Decide(chat, id string, approve bool) error {
	if b.d == nil {
		return errDesktopDisabled
	}
	return b.d.Decide(chat, id, approve)
}

func (b *ComputerUse) Stop() {
	if b.d != nil {
		b.d.Stop()
	}
}
