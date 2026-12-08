package store

import (
	"context"
	"errors"
	"testing"
)

func TestAuthSettingsRoundTrip(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if _, err := s.GetAuthSettings(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty settings: %v", err)
	}
	direct := AuthSettings{Mode: "direct", ClientID: "cid", ClientSecret: "secret"}
	if err := s.SaveAuthSettings(ctx, direct); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetAuthSettings(ctx); err != nil || got != direct {
		t.Fatalf("direct: %+v %v", got, err)
	}
	broker := AuthSettings{Mode: "broker", BrokerURL: "https://broker.example.com"}
	if err := s.SaveAuthSettings(ctx, broker); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetAuthSettings(ctx); err != nil || got != broker {
		t.Fatalf("saving broker must drop the old client credentials: %+v %v", got, err)
	}
	if err := s.ClearAuthSettings(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetAuthSettings(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cleared settings: %v", err)
	}
}
