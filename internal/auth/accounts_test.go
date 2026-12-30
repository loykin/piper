package auth_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/auth"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/controlstore/sqlite"
)

func ptr[T any](v T) *T { return &v }

// signUpProvider is f's provider with sign-up turned on.
func (f *agentFixture) signUpProvider() *auth.Provider {
	exec := f.control.Executor()
	return auth.New(auth.Config{SigningKey: []byte("test-signing-key"), SignUp: true}, f.users,
		sqlite.NewMemberRepo(exec, store.PrimarySource),
		sqlite.NewSessionRepo(exec, store.PrimarySource),
		sqlite.NewAgentTokenRepo(exec, store.PrimarySource))
}

func (f *agentFixture) signsIn(p *auth.Provider, name, password string) error {
	_, err := p.Login(context.Background(), name, password)
	return err
}

// TestTheLastAdminStays: whatever takes the last admin away is refused, as
// the first-run setup would open to anybody or nobody could manage users. An
// admin who cannot sign in does not count.
func TestTheLastAdminStays(t *testing.T) {
	f := newAgentFixture(t)
	ctx := context.Background()
	root := f.user(t, "root", true, nil)
	second := f.user(t, "second", true, nil)
	if _, err := f.provider.UpdateUser(ctx, second.ID, security.UpdateUserInput{Disabled: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	refused := map[string]error{"delete": f.provider.DeleteUser(ctx, root.ID)}
	_, refused["demote"] = f.provider.UpdateUser(ctx, root.ID, security.UpdateUserInput{SystemAdmin: ptr(false)})
	_, refused["disable"] = f.provider.UpdateUser(ctx, root.ID, security.UpdateUserInput{Disabled: ptr(true)})
	for what, err := range refused {
		if !errors.Is(err, security.ErrLastAdmin) {
			t.Errorf("%s the last admin: %v, want ErrLastAdmin", what, err)
		}
	}
	if err := f.signsIn(f.provider, "root", "password-root"); err != nil {
		t.Fatalf("the last admin after the refusals: %v", err)
	}
	// With another active admin each of them may go, but not both at once.
	if _, err := f.provider.UpdateUser(ctx, second.ID, security.UpdateUserInput{Disabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, id := range []string{root.ID, second.ID} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = f.provider.DeleteUser(ctx, id)
		}()
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("two admins deleted at once: %v and %v, want exactly one refused", errs[0], errs[1])
	}
}

// TestSignUpWaitsForApproval: an account somebody asked for does nothing
// until an admin approves it, and only its owner learns that it waits.
func TestSignUpWaitsForApproval(t *testing.T) {
	f := newAgentFixture(t)
	ctx := context.Background()
	p := f.signUpProvider()
	if _, err := p.SignUp(ctx, "early", "password-early"); !errors.Is(err, security.ErrSignUpClosed) {
		t.Fatalf("sign-up before the first admin: %v, want ErrSignUpClosed", err)
	}
	f.user(t, "root", true, nil)
	if _, err := f.provider.SignUp(ctx, "off", "password-off"); !errors.Is(err, security.ErrSignUpClosed) {
		t.Fatalf("sign-up while turned off: %v, want ErrSignUpClosed", err)
	}
	u, err := p.SignUp(ctx, " Dana ", "password-dana")
	if err != nil || u.Username != "dana" || !u.Pending || u.SystemAdmin {
		t.Fatalf("sign-up = %+v, %v; want a pending standard account", u, err)
	}
	if _, err := p.SignUp(ctx, "dana", "password-other"); !errors.Is(err, security.ErrUsernameTaken) {
		t.Fatalf("second sign-up as dana: %v, want ErrUsernameTaken", err)
	}
	if err := f.signsIn(p, "dana", "password-dana"); !security.Refused(err) || !strings.Contains(err.Error(), "waiting for an admin") {
		t.Fatalf("sign-in while waiting: %v, want the reason", err)
	}
	if err := f.signsIn(p, "dana", "wrong"); err == nil || err.Error() != "invalid credentials" {
		t.Fatalf("wrong password while waiting: %v, want invalid credentials only", err)
	}
	if got, err := p.ApproveUser(ctx, u.ID); err != nil || got.Pending {
		t.Fatalf("approve = %+v, %v", got, err)
	}
	if err := f.signsIn(p, "dana", "password-dana"); err != nil {
		t.Fatalf("sign-in once approved: %v", err)
	}
	if _, err := p.ApproveUser(ctx, "missing"); !errors.Is(err, security.ErrUserNotFound) {
		t.Fatalf("approve a missing user: %v, want ErrUserNotFound", err)
	}
}

func TestSignUpsThatWaitAreBounded(t *testing.T) {
	f := newAgentFixture(t)
	f.user(t, "root", true, nil)
	for i := range auth.MaxPendingAccounts {
		name := "waiting-" + strings.Repeat("x", i)
		if err := f.users.Create(context.Background(), &auth.User{ID: name, Username: name, Pending: true}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.signUpProvider().SignUp(context.Background(), "one-more", "password-more"); !errors.Is(err, security.ErrSignUpClosed) {
		t.Fatalf("sign-up over the limit: %v, want ErrSignUpClosed", err)
	}
}

// TestPasswordChangesEndSessions: a change asks for the current password and
// keeps only the caller's new session, a reset keeps none.
func TestPasswordChangesEndSessions(t *testing.T) {
	f := newAgentFixture(t)
	ctx := context.Background()
	dana := f.user(t, "dana", false, nil)
	login := func(password string) string {
		t.Helper()
		result, err := f.provider.Login(ctx, "dana", password)
		if err != nil {
			t.Fatal(err)
		}
		return result.RefreshToken
	}
	works := func(refresh string) bool {
		_, err := f.provider.Refresh(ctx, refresh)
		return err == nil
	}
	old := login("password-dana")
	if _, err := f.provider.ChangePassword(ctx, dana.ID, "wrong", "password-new"); !errors.Is(err, security.ErrWrongPassword) {
		t.Fatalf("change without the current password: %v, want ErrWrongPassword", err)
	}
	for _, next := range []string{"short", "password-dana"} {
		if _, err := f.provider.ChangePassword(ctx, dana.ID, "password-dana", next); !errors.Is(err, security.ErrUserInvalid) {
			t.Fatalf("change to %q: %v, want ErrUserInvalid", next, err)
		}
	}
	if !works(old) {
		t.Fatal("a refused change ended the session")
	}
	old = login("password-dana")
	changed, err := f.provider.ChangePassword(ctx, dana.ID, "password-dana", "password-new")
	if err != nil {
		t.Fatal(err)
	}
	if works(old) || !works(changed.RefreshToken) {
		t.Fatal("a change must end the other sessions and keep the caller's new one")
	}
	if err := f.signsIn(f.provider, "dana", "password-dana"); err == nil {
		t.Fatal("the old password still works")
	}

	last := login("password-new")
	if err := f.provider.ResetPassword(ctx, dana.ID, "password-temp", true); err != nil {
		t.Fatal(err)
	}
	if works(last) {
		t.Fatal("a session outlived the reset")
	}
	result, err := f.provider.Login(ctx, "dana", "password-temp")
	if err != nil || !result.User.MustChangePassword {
		t.Fatalf("sign-in with the temporary password = %+v, %v; want must_change_password", result, err)
	}
	if result, err = f.provider.ChangePassword(ctx, dana.ID, "password-temp", "password-own"); err != nil || result.User.MustChangePassword {
		t.Fatalf("change of the temporary password = %+v, %v", result, err)
	}
}

// TestDisabledUserIsOutAtOnce: the open session and the access token stop,
// and enabling asks for the password again.
func TestDisabledUserIsOutAtOnce(t *testing.T) {
	f := newAgentFixture(t)
	ctx := context.Background()
	dana := f.user(t, "dana", false, nil)
	session, err := f.provider.Login(ctx, "dana", "password-dana")
	if err != nil {
		t.Fatal(err)
	}
	authenticate := func() error {
		req := httptest.NewRequest(http.MethodGet, "/api/projects", nil)
		req.Header.Set("Authorization", "Bearer "+session.AccessToken)
		_, err := f.provider.Authenticate(ctx, req)
		return err
	}
	if err := authenticate(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.provider.UpdateUser(ctx, dana.ID, security.UpdateUserInput{Disabled: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	if err := authenticate(); !security.Refused(err) {
		t.Fatalf("a disabled user's access token: %v, want refused", err)
	}
	if err := f.signsIn(f.provider, "dana", "password-dana"); !security.Refused(err) {
		t.Fatalf("a disabled user's sign-in: %v, want refused", err)
	}
	if _, err := f.provider.UpdateUser(ctx, dana.ID, security.UpdateUserInput{Disabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.provider.Refresh(ctx, session.RefreshToken); !security.Refused(err) {
		t.Fatalf("the session from before: %v, want refused", err)
	}
}

// TestRepeatedAttemptsWait: wrong passwords from one address slow that
// address down for that account, not the account's owner elsewhere, and a
// forged header does not reset the count.
func TestRepeatedAttemptsWait(t *testing.T) {
	gin.SetMode(gin.TestMode)
	f := newAgentFixture(t)
	f.user(t, "root", true, nil)
	router := gin.New()
	auth.NewHandler(f.signUpProvider(), f.provider, false).RegisterPublicRoutes(router.Group("/api"))
	post := func(path, address, username, password string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(auth.Credentials{Username: username, Password: password})
		req := httptest.NewRequest(http.MethodPost, "/api/auth/"+path, strings.NewReader(string(body)))
		req.RemoteAddr = address + ":1234"
		req.Header.Set("X-Forwarded-For", password)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	for i := range 5 {
		if rec := post("login", "10.0.0.1", "root", "wrong"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("wrong password %d: %d", i+1, rec.Code)
		}
	}
	held := post("login", "10.0.0.1", "ROOT ", "password-root")
	if held.Code != http.StatusTooManyRequests || held.Header().Get("Retry-After") == "" {
		t.Fatalf("the attempt after five wrong ones: %d %s, want 429 with Retry-After", held.Code, held.Body)
	}
	if rec := post("login", "10.0.0.2", "root", "password-root"); rec.Code != http.StatusOK {
		t.Fatalf("the owner from another address: %d %s", rec.Code, rec.Body)
	}
	last := 0
	for i := range 6 {
		last = post("signup", "10.0.0.3", "person-"+strings.Repeat("x", i), "password-person").Code
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("the sixth sign-up from one address: %d, want 429", last)
	}
}
