package backup

import (
	"context"
	"log/slog"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"example.com/app/internal/platform/mail"
	"example.com/app/internal/platform/s3"
)

// Tests live in backup_test, because testkit imports this package.

func (m *Maker) SetClock(now time.Time) { m.now = func() time.Time { return now } }

func (m *Maker) SetTimeout(d time.Duration) { m.timeout = d }

func (m *Maker) Storage() *s3.Client { return m.storage }

// WorkDaily and WorkCheck make one attempt at a job.
func WorkDaily(ctx context.Context, m *Maker, sender mail.Sender, row *rivertype.JobRow) error {
	l := slog.New(slog.DiscardHandler)
	return (&dailyWorker{maker: m, alarm: alarm{sender, m.config.AlertEmail, m.config.Host, l}, log: l}).Work(ctx, &river.Job[dailyJob]{JobRow: row})
}

func WorkCheck(ctx context.Context, m *Maker, sender mail.Sender, row *rivertype.JobRow) error {
	l := slog.New(slog.DiscardHandler)
	return (&checkWorker{maker: m, alarm: alarm{sender, m.config.AlertEmail, m.config.Host, l}}).Work(ctx, &river.Job[checkJob]{JobRow: row})
}

var (
	WriteWhole      = writeWhole
	WriteOrMakeRoom = writeOrMakeRoom
)
