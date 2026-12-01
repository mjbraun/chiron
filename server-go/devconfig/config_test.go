package devconfig

import "testing"

func TestParseConfig(t *testing.T) {
	c, err := Parse(`
# the sprite
url = https://chiron.example
key=op://<vault>/<item>/password
op_account = flyio
`)
	if err != nil {
		t.Fatal(err)
	}
	if c.URL != "https://chiron.example" || c.Key != "op://<vault>/<item>/password" || c.OpAccount != "flyio" {
		t.Fatalf("got %+v", c)
	}
}

func TestParseConfigRejectsUnknownAndMalformed(t *testing.T) {
	if _, err := Parse("host = x\n"); err == nil {
		t.Fatal("unknown setting accepted")
	}
	if _, err := Parse("just words\n"); err == nil {
		t.Fatal("malformed line accepted")
	}
}

// The book answers under /chiron at the sprite's address, unless the
// config says where it is itself: on the sprite, its own port.
func TestTheBookIsUnderTheSpritesAddressOrWhereTheConfigSays(t *testing.T) {
	c, err := Parse("url = https://chiron.example/\nkey = k\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := c.BookURL(); got != "https://chiron.example/chiron" {
		t.Errorf("under the sprite: %q", got)
	}
	c, err = Parse("url = http://127.0.0.1:8082\nbook = http://127.0.0.1:8081/\nkey = k\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := c.BookURL(); got != "http://127.0.0.1:8081" {
		t.Errorf("its own: %q", got)
	}
}
