package scheduler

import (
	"context"
	"testing"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/common"
	"github.com/LeanerCloud/cloud-commitments-go/pkg/provider"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/credentials"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

func TestCollectGCPForAccount_ADCScope(t *testing.T) {
	dummyTS := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "tok"})

	t.Run("cross-project without client email fails closed and never uses nil ambient config", func(t *testing.T) {
		factory := new(MockProviderFactory)
		s := &Scheduler{
			providerFactory: factory,
			gcpFindADC: func(_ context.Context, _ ...string) (*google.Credentials, error) {
				return &google.Credentials{ProjectID: "host-proj", TokenSource: dummyTS}, nil
			},
		}
		acct := config.CloudAccount{
			ID:           "acct-gcp",
			Provider:     "gcp",
			GCPAuthMode:  "application_default",
			GCPProjectID: "other-proj",
		}
		recs, gap, err := s.collectGCPForAccount(context.Background(), acct, false)
		assert.Nil(t, recs)
		assert.Nil(t, gap)
		require.Error(t, err)
		assert.ErrorIs(t, err, credentials.ErrGCPNotHostProject)
		assert.NotContains(t, err.Error(), "host-proj")
		factory.AssertNotCalled(t, "CreateAndValidateProvider", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("client email impersonates SA and passes pinned project and token source", func(t *testing.T) {
		rc := new(MockRecommendationsClient)
		rc.On("GetAllRecommendations", mock.Anything).Return([]common.Recommendation{}, nil).Once()
		prov := new(MockProvider)
		prov.On("GetRecommendationsClient", mock.Anything).Return(rc, nil).Once()

		factory := new(MockProviderFactory)
		factory.On("CreateAndValidateProvider", mock.Anything, "gcp", mock.MatchedBy(func(cfg *provider.Config) bool {
			return cfg != nil && cfg.GCPProjectID == "other-proj" && cfg.GCPTokenSource == dummyTS
		})).Return(prov, nil).Once()

		var gotSA string
		s := &Scheduler{
			providerFactory: factory,
			gcpImpersonateSA: func(_ context.Context, targetPrincipal string, _ []string) (oauth2.TokenSource, error) {
				gotSA = targetPrincipal
				return dummyTS, nil
			},
		}
		acct := config.CloudAccount{
			ID:             "acct-gcp",
			Provider:       "gcp",
			GCPAuthMode:    "application_default",
			GCPProjectID:   "other-proj",
			GCPClientEmail: "cudly@other-proj.iam.gserviceaccount.com",
		}
		_, _, err := s.collectGCPForAccount(context.Background(), acct, false)
		require.NoError(t, err)
		assert.Equal(t, acct.GCPClientEmail, gotSA)
		factory.AssertExpectations(t)
		rc.AssertExpectations(t)
	})

	t.Run("empty project id fails closed", func(t *testing.T) {
		factory := new(MockProviderFactory)
		s := &Scheduler{providerFactory: factory}
		acct := config.CloudAccount{
			ID:           "acct-gcp",
			Provider:     "gcp",
			GCPAuthMode:  "application_default",
			GCPProjectID: "  ",
		}
		recs, gap, err := s.collectGCPForAccount(context.Background(), acct, false)
		assert.Nil(t, recs)
		assert.Nil(t, gap)
		require.Error(t, err)
		assert.ErrorIs(t, err, credentials.ErrGCPMissingProjectID)
		factory.AssertNotCalled(t, "CreateAndValidateProvider", mock.Anything, mock.Anything, mock.Anything)
	})
}
