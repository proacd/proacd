package cli

import "testing"

func TestParseEnvironment(t *testing.T) {
	got, err := parseEnvironment("prod,replicas=4,domain=api.acme.com")
	if want := (ServiceEnvironment{Environment: "prod", Replicas: 4, Domain: "api.acme.com"}); err != nil || got != want {
		t.Fatalf("%+v, %v", got, err)
	}
	if got, err := parseEnvironment("dev"); err != nil || got.Replicas != 1 {
		t.Fatalf("%+v, %v", got, err)
	}
	for _, bad := range []string{"dev,replicas=x", "dev,cpu=1"} {
		if _, err := parseEnvironment(bad); err == nil {
			t.Errorf("%s must be refused", bad)
		}
	}
}
