package discordbot

import "testing"

// The REST client is built without any I/O, so the constructor helper can be
// exercised without a gateway connection.
func TestNewRESTClient(t *testing.T) {
	if r := newRESTClient("token"); r == nil {
		t.Fatal("newRESTClient returned nil for a non-empty token")
	}
}
