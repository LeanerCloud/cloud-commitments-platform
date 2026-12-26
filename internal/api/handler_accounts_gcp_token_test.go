package api

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

type blockingTokenSource struct {
	unblock <-chan struct{}
}

func (b blockingTokenSource) Token() (*oauth2.Token, error) {
	<-b.unblock
	return &oauth2.Token{AccessToken: "late"}, nil
}

type errTokenSource struct {
	err error
}

func (e errTokenSource) Token() (*oauth2.Token, error) { return nil, e.err }

func TestGCPTokenExchangeAttempt_TimeoutNotRetriable(t *testing.T) {
	t.Parallel()
	unblock := make(chan struct{})
	defer close(unblock)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err, retriable := gcpTokenExchangeAttempt(ctx, blockingTokenSource{unblock: unblock})
	require.Error(t, err)
	assert.False(t, retriable, "timeout/cancellation must not trigger another 15s retry")
}

func TestGCPTokenExchangeAttempt_IAMPropagationRetriable(t *testing.T) {
	t.Parallel()
	_, err, retriable := gcpTokenExchangeAttempt(context.Background(), errTokenSource{
		err: errors.New("IAM_PERMISSION_DENIED: iam.serviceAccounts.getAccessToken"),
	})
	require.Error(t, err)
	assert.True(t, retriable)
}
