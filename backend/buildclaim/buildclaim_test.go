package buildclaim

import (
	"context"
	"slices"
	"testing"
)

func TestClaimsKeepTheNewestArrival(t *testing.T) {
	var claims Claims
	first, second, third := claims.Arrive(), claims.Arrive(), claims.Arrive()

	old := claims.Claim("a", first)
	other := claims.Claim("b", first)
	newest := claims.Claim("a", third)
	late := claims.Claim("a", second)
	if !old.Superseded() || !late.Superseded() || newest.Superseded() || other.Superseded() {
		t.Fatalf("superseded: old %v, late %v, newest %v, other %v", old.Superseded(), late.Superseded(), newest.Superseded(), other.Superseded())
	}

	old.Release()
	late.Release()
	if claims.latest["a"] != newest {
		t.Fatal("an old build's cleanup removed the newer entry")
	}
	newest.Release()
	newest.Release()
	other.Release()
	if len(claims.latest) != 0 {
		t.Fatalf("%d entries left after every build finished", len(claims.latest))
	}
}

func TestClaimContext(t *testing.T) {
	var claims Claims
	c := claims.Claim("a", claims.Arrive())
	ctx, cancel := c.BuildContext(context.Background())
	defer cancel()
	c.Release()
	if ctx.Err() != nil {
		t.Fatal("releasing a claim cancelled its build")
	}

	c = claims.Claim("a", claims.Arrive())
	ctx, cancel = c.BuildContext(context.Background())
	defer cancel()
	claims.Claim("a", claims.Arrive())
	<-ctx.Done()

	var none *Claim
	ran := false
	if !none.IfCurrent(func() { ran = true }) || !ran || none.Superseded() {
		t.Fatal("a build without a claim must always run")
	}
	none.Release()
}

func TestNewerBuildWaitsForARolloutInProgress(t *testing.T) {
	var claims Claims
	old := claims.Claim("a", claims.Arrive())
	started, finish, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var order []string
	go old.IfCurrent(func() {
		close(started)
		<-finish
		order = append(order, "old")
	})
	<-started
	newer := claims.Claim("a", claims.Arrive())
	go func() {
		defer close(done)
		newer.IfCurrent(func() { order = append(order, "newer") })
	}()
	close(finish)
	<-done
	if !slices.Equal(order, []string{"old", "newer"}) {
		t.Fatalf("order = %v, want the rollout in progress first", order)
	}
	if old.IfCurrent(func() { t.Error("a superseded build changed the service") }) {
		t.Error("a superseded build is still current")
	}
}
