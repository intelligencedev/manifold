package inputrequest

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRequestIsExternallyAnswerable(t *testing.T) {
	t.Parallel()

	assert.True(t, Request{Kind: KindClarification}.IsExternallyAnswerable())
	assert.False(t, Request{Kind: KindHumanApproval}.IsExternallyAnswerable())
	assert.False(t, Request{Kind: KindCredentialConsent}.IsExternallyAnswerable())
	assert.False(t, Request{Kind: KindDestructiveConfirmation}.IsExternallyAnswerable())
	assert.False(t, Request{Kind: KindDesktopControlApproval}.IsExternallyAnswerable())
	assert.False(t, Request{Kind: ""}.IsExternallyAnswerable(), "legacy unclassified requests must default to desktop-only")
	assert.False(t, Request{Kind: Kind("unknown")}.IsExternallyAnswerable())
}
