package nodeexporter

import (
	"io"
	"time"

	"github.com/manasseh-fikadu/bield/internal/hostmetrics"
)

// Parse reads an answer that came at now, as a Poller does.
func Parse(r io.Reader, now time.Time) (hostmetrics.Sample, hostmetrics.Info, error) {
	s, err := parse(r, now)
	return s.sample, s.info, err
}
