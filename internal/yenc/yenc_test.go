package yenc

import (
	"bytes"
	"errors"
	"os"
	"testing"
)

// article.txt comes from sabctools, the encoder used by SABnzbd.
func sample(t *testing.T) (article, want []byte) {
	article, err := os.ReadFile("testdata/article.txt")
	if err != nil {
		t.Fatal(err)
	}
	for range 6 {
		for b := range 256 {
			want = append(want, byte(b))
		}
	}
	return article, append(want, bytes.Repeat([]byte{0xe0, 0xd6, 0xe3, 0x13, 0x2e}, 50)...)
}

func TestDecode(t *testing.T) {
	article, want := sample(t)
	part, err := Decode(append([]byte("Vorspann\r\n"), article...))
	if err != nil || part.Damaged || part.Name != "test ä.bin" || part.FileSize != 9000 || part.Offset != 3000 {
		t.Fatalf("%v %+v", err, part)
	}
	if !bytes.Equal(part.Data, want) {
		t.Error("data differs")
	}
}

func TestDamageIsNoticed(t *testing.T) {
	article, _ := sample(t)
	flipped := bytes.Clone(article)
	flipped[len(flipped)/2] ^= 1
	for name, body := range map[string][]byte{"corrupted": flipped, "cut off": article[:len(article)/2]} {
		if part, err := Decode(body); err != nil || !part.Damaged {
			t.Errorf("%s: %v, Damaged=%v", name, err, part.Damaged)
		}
	}
	if _, err := Decode([]byte("only text\r\nwithout data")); !errors.Is(err, ErrNoYEnc) {
		t.Error(err)
	}
}

func FuzzDecode(f *testing.F) {
	f.Add([]byte("=ybegin line=128 size=3 name=x\n=ypart begin=1 end=3\nabc\n=yend size=3 crc32=0"))
	f.Fuzz(func(_ *testing.T, body []byte) { Decode(body) })
}
