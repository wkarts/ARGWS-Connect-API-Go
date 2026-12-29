package connect

import "testing"

func TestExternalFlowEndpointsUnavailable(t *testing.T) {
	t.Setenv("META_BUSINESS_ENABLED", "true")
	t.Setenv("META_COMPAT_ENABLED", "true")
	s, _, _ := graphFixture(t)
	want(t, s, "GET", "/meta/flows/find/one", "one-token", "", 501)
	want(t, s, "POST", "/meta/flows/create/one", "one-token", `{"name":"fixture"}`, 501)
	graphFixtureRequest(t, s, "GET", "/graph/v27.0/5511999991234/flows", "one-token", "", 501)
	graphFixtureRequest(t, s, "POST", "/graph/v27.0/5511999991234/flows", "one-token", `{"name":"fixture"}`, 501)
	graphPOST(t, s, "one-token", `{"to":"5511999997777","type":"interactive","interactive":{"type":"flow","action":{"name":"flow"}}}`, 501)
}
