package plugin

import (
	"fmt"
	"sync"
	"testing"

	asynctest "github.com/monstercameron/GoWebComponents/v8/testkit/async"
)

// TestHostConcurrentRegisterAndDispatchNoDeadlock exercises Register (which holds
// registerMu across the Setup callback while Setup's Add* calls take stateMu) racing
// with concurrent dispatch and reads. It confirms the two-lock design does not
// deadlock and survives concurrent access. (The Go race detector is unavailable on
// this platform, so correctness w.r.t. data races is by construction — all mutable
// Host state is guarded by stateMu and no lock is held across a plugin callback.)
func TestHostConcurrentRegisterAndDispatchNoDeadlock(parseT *testing.T) {
	asynctest.NoGoroutineLeaks(parseT)
	host := NewHost(HostOptions{Capabilities: []Capability{CapabilityRouter, CapabilityAsyncData}})
	var wg sync.WaitGroup

	wg.Go(func() {
		for i := 0; i < 50; i++ {
			_ = host.Register(Define(Manifest{
				ID:       fmt.Sprintf("p%d", i),
				Version:  "1.0.0",
				Tier:     TierExperimental,
				Requires: []Capability{CapabilityRouter, CapabilityAsyncData},
			}, func(innerHost *Host) (CleanupFunc, error) {
				_ = innerHost.AddRouteGuard(func(RouteRequest) GuardDecision { return GuardDecision{} })
				_ = innerHost.AddCacheKeyDecorator(func(key string) string { return key })
				return nil, nil
			}))
		}
	})

	for range 4 {
		wg.Go(func() {
			for range 200 {
				_ = host.EvaluateRoute(RouteRequest{Path: "/x"})
				_ = host.DecorateCacheKey("k")
				host.NotifyNavigation(NavigationEvent{Path: "/x"})
				_ = host.Plugins()
			}
		})
	}

	wg.Wait()
}
