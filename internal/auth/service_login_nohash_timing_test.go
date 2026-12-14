package auth

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

// A password-less account must cost one bcrypt compare, like every other
// failed login, so response time does not reveal the account state (P2-4).
func TestLogin_NoPasswordHash_RunsDummyCompare(t *testing.T) {
	ctx := context.Background()
	store := new(MockStore)
	service := createTestService(store, new(MockEmailSender))
	service.bcryptCostOverride = 10

	ref, err := bcrypt.GenerateFromPassword([]byte("x"), 10)
	require.NoError(t, err)
	begin := time.Now()
	_ = service.verifyPassword("y", string(ref))
	compare := time.Since(begin)

	user := createTestUser(t, "irrelevant")
	user.PasswordHash = ""
	store.On("GetUserByEmail", ctx, user.Email).Return(user, nil).Once()
	store.On("RecordFailedLogin", mock.Anything, mock.Anything).Return(nil).Maybe()

	begin = time.Now()
	_, err = service.Login(ctx, LoginRequest{Email: user.Email, Password: "whatever"})
	elapsed := time.Since(begin)

	require.Error(t, err)
	require.GreaterOrEqual(t, elapsed, compare/2, "no bcrypt compare ran for an account without a password hash")
}
