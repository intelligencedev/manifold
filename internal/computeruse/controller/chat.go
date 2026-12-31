package controller

import (
	"cmp"
	"context"
	"errors"

	cu "manifold/internal/computeruse"
)

// RunChat executes one autonomous multi-turn desktop operation for a chat tool call.
// It returns ErrStopped once the user stopped anything since stops was read.
// Only the active chat vision model is required; Decisions is no longer on the critical path.
func (d *Desktop) RunChat(ctx context.Context, chat, model, goal string, stops uint64) (Status, error) {
	scope, err := cu.ParseTask(goal)
	if err != nil {
		return Status{}, err
	}
	routes, err := d.lookup(ctx, chat, false)
	activeChatModel := cmp.Or(routes.ChatModel, routes.Vision.DefaultModel)
	if err != nil || (model != "" && model != activeChatModel) {
		return Status{}, errors.New("active chat model changed or unavailable")
	}
	if displayRoute(routes.Vision.BaseURL, routes.Vision.DefaultModel) == "" {
		return Status{}, errors.New("configure a vision-capable chat model for desktop control")
	}
	done := make(chan Status, 1)
	if err := d.start(ctx, chat, scope, done, stops); err != nil {
		return Status{}, err
	}
	return <-done, nil
}
