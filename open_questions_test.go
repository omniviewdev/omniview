package main

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/internal/consent"
)

type unanswered struct {
	consent.Presenter
	asked, answer chan bool
}

func (u unanswered) Approve(context.Context, access.Confirmation) (bool, error) {
	u.asked <- true
	return <-u.answer, nil
}

func TestAQuestionIsCountedWhileItIsOpen(t *testing.T) {
	inner := unanswered{Presenter: nil, asked: make(chan bool), answer: make(chan bool)}
	questions, count := countQuestions(inner)
	answered := make(chan bool)
	go func() {
		yes, err := questions.Approve(t.Context(), access.Confirmation{})
		assert.NoError(t, err)
		answered <- yes
	}()

	<-inner.asked
	require.Equal(t, 1, count())
	inner.answer <- true
	require.True(t, <-answered)
	require.Zero(t, count())
}
