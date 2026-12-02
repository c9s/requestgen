package multitype

import (
	"testing"

	"github.com/google/uuid"
)

func TestMulti(t *testing.T) {
	a, err := (&ARequest{}).Symbol("BTCUSDT").GetParameters()
	if err != nil || a["symbol"] != "BTCUSDT" || len(a) != 1 {
		t.Fatalf("A params: %v %v", a, err)
	}

	b, err := (&BRequest{}).Ids([]uuid.UUID{uuid.New()}).GetParameters()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := b["symbol"]; ok {
		t.Fatalf("B must not have A's symbol field: %v", b)
	}

	if _, err := (&DRequest{}).Side(SideTypeSell).GetParameters(); err != nil {
		t.Fatal(err)
	}
	if _, err := (&DRequest{}).Side("hold").GetParameters(); err == nil {
		t.Fatal("expected invalid side error")
	}
}
