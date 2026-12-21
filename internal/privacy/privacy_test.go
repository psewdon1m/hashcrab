package privacy

import (
	"bytes"
	"net"
	"testing"
)

func TestProtectRoundTripAndBinding(t *testing.T) {
	p, err := New(bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32), bytes.Repeat([]byte{3}, 32), "2026-08", "2026-07", "fp.v1")
	if err != nil {
		t.Fatal(err)
	}
	protected, err := p.Protect("req-1", net.ParseIP("2001:db8::1"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.Unprotect("req-1", protected)
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != "2001:db8::1" {
		t.Fatalf("got %s", got)
	}
	if protected.EndpointFingerprint == "" || protected.PreviousBridgeFingerprint == "" {
		t.Fatal("missing fingerprints")
	}
	if _, err := p.Unprotect("req-other", protected); err == nil {
		t.Fatal("ciphertext must be bound to request ID")
	}
}

func TestNonceProducesDifferentCiphertext(t *testing.T) {
	p, _ := New(bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32), nil, "epoch", "", "fp.v1")
	a, _ := p.Protect("req", net.ParseIP("192.0.2.1"))
	b, _ := p.Protect("req", net.ParseIP("192.0.2.1"))
	if a.Ciphertext == b.Ciphertext || a.Nonce == b.Nonce {
		t.Fatal("nonce reuse detected")
	}
}
