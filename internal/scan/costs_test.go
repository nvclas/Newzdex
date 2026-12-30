package scan

import (
	"testing"
	"time"

	"newzdex/internal/check"
)

type slowSource struct{ check.Source }

func (slowSource) Missing([]string) ([]string, error) {
	time.Sleep(20 * time.Millisecond)
	return nil, nil
}

func (slowSource) Body(string) ([]byte, error) { time.Sleep(40 * time.Millisecond); return nil, nil }

func TestCostsShowWhereTheTimeGoes(t *testing.T) {
	spent := &costs{}
	source := timed{slowSource{}, spent}
	source.Missing(make([]string, 12))
	source.Body("a@b")
	source.Body("c@d")
	if ask, load := time.Duration(spent.asking.Load()), time.Duration(spent.downloading.Load()); ask < 20*time.Millisecond || load < 80*time.Millisecond || ask > load {
		t.Errorf("asking %s, downloading %s", ask, load)
	}

	spent = &costs{}
	for d, n := range map[*duration]time.Duration{&spent.reading: 1, &spent.waiting: 2, &spent.asking: 3, &spent.downloading: 4, &spent.saving: 5} {
		d.Store(int64(n * 200 * time.Second))
	}
	spent.releases.Store(200)
	spent.gone.Store(30)
	spent.asked.Store(2400)
	spent.downloaded.Store(700)
	want := "200 releases, 30 of them gone (each: 1s reading the index, 2s waiting for a connection, 3s asking for 12 articles, 4s downloading 3.5, 5s saving)"
	if got := spent.String(); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
