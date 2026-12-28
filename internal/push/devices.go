package push

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
)

const (
	// maxDevices is how many there may be.
	maxDevices = 32
	// maxName is in characters.
	maxName = 64
	// testEvery is how often one can be tried.
	testEvery = 10 * time.Second
)

var (
	// ErrInvalid means that a name or what the browser gave cannot be used, or that there
	// are too many devices.
	ErrInvalid = errors.New("this device cannot be registered or changed so")
	// ErrChanged means that a device is not as the page had it, or is gone.
	ErrChanged = errors.New("this device was changed or deleted meanwhile")
	// ErrTooSoon means that a device was tried just now.
	ErrTooSoon = errors.New("this device was tried just now; wait some seconds")
)

// Device is a browser that the user registered.
type Device struct {
	ID       uuid.UUID
	Revision int64
	// Session is that of the login it was registered in; nil when that is over.
	Session        []byte
	Name, Platform string
	Enabled        bool
	// Reaches says that something can be sent to it. Otherwise it has to be registered anew.
	Reaches bool
	Last    Result
}

// Ref is a device as a page had it.
type Ref struct {
	ID       uuid.UUID
	Revision int64
}

// Subscription is what a browser gave when it subscribed.
type Subscription struct {
	// Ref is the device that is registered anew; the zero value for another one.
	Ref
	Session        []byte
	Name, Platform string
	// PublicKey is what it subscribed with.
	PublicKey              string
	Endpoint, P256dh, Auth string
	ExpiresAt              *time.Time
}

func isName(s string) bool {
	return s != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= maxName && !strings.ContainsFunc(s, unicode.IsControl)
}

// Devices are all there are, the latest first.
func (s *Service) Devices(ctx context.Context) ([]Device, error) {
	rows, err := dbq.New(s.Pool).PushDevices(ctx, s.Clock.Now())
	if err != nil {
		return nil, fmt.Errorf("list the devices for notifications: %w", err)
	}
	out := make([]Device, len(rows))
	for i, r := range rows {
		d := r.PushDevice
		out[i] = Device{ID: d.ID, Revision: d.Revision, Session: d.Session, Name: d.Name, Platform: d.Platform, Enabled: d.Enabled, Reaches: r.Reaches, Last: Result(d.LastResult)}
	}
	return out, nil
}

// Subscribe registers a browser, which the user has asked for there. A new one is off. One
// that was there before keeps its name and whether it is on, and what waits for it is not
// sent any more.
func (s *Service) Subscribe(ctx context.Context, in Subscription) (uuid.UUID, error) {
	in.Name = strings.TrimSpace(in.Name)
	if s.PublicKey() == "" || in.PublicKey != s.PublicKey() || !isName(in.Name) || !isName(in.Platform) || in.ExpiresAt != nil && !in.ExpiresAt.After(s.Clock.Now()) {
		return uuid.Nil, ErrInvalid
	}
	plain, err := in.encode()
	if err != nil {
		return uuid.Nil, err
	}
	print, id := sha256.Sum256([]byte(in.Endpoint)), in.ID
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// One after another, so that no two take the last place.
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		switch d, err := q.PushDeviceAt(ctx, print[:]); {
		case err == nil && id != uuid.Nil && id != d.ID:
			return ErrChanged
		case err == nil:
			id = d.ID
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		if id == uuid.Nil {
			n, err := q.CountPushDevices(ctx)
			if err != nil {
				return err
			}
			if n >= maxDevices {
				return ErrInvalid
			}
			id = uuid.New()
			return q.AddPushDevice(ctx, dbq.AddPushDeviceParams{
				ID: id, Session: in.Session, Name: in.Name, Platform: in.Platform, Fingerprint: print[:],
				Subscription: s.Vault.Seal(sealedAs(id), plain), ExpiresAt: in.ExpiresAt, Now: s.Clock.Now(),
			})
		}
		d, err := q.PushDevice(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && in.ID != uuid.Nil && d.Revision != in.Revision {
			return ErrChanged
		}
		if err != nil {
			return err
		}
		if err := q.CancelPushes(ctx, id); err != nil {
			return err
		}
		return q.RenewPushDevice(ctx, dbq.RenewPushDeviceParams{
			ID: id, Session: in.Session, Platform: in.Platform, Fingerprint: print[:],
			Subscription: s.Vault.Seal(sealedAs(id), plain), ExpiresAt: in.ExpiresAt,
		})
	})
	return id, wrap("register a device for notifications", err)
}

// sealedAs is the name under which the subscription of a device is sealed.
func sealedAs(device uuid.UUID) string { return "push_devices/" + device.String() }

// wrap says what went wrong, but for the errors that a page can act on.
func wrap(what string, err error) error {
	if err == nil || errors.Is(err, ErrInvalid) || errors.Is(err, ErrChanged) || errors.Is(err, ErrTooSoon) {
		return err
	}
	return fmt.Errorf("%s: %w", what, err)
}

// edit does something with a device if it is as the page had it.
func (s *Service) edit(ctx context.Context, ref Ref, fn func(q *dbq.Queries, d dbq.PushDevice) error) error {
	return wrap("change a device for notifications", pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		d, err := q.PushDevice(ctx, ref.ID)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && d.Revision != ref.Revision {
			return ErrChanged
		}
		if err != nil {
			return err
		}
		return fn(q, d)
	}))
}

// Change gives a device another name, or turns it on or off; nil leaves either as it is.
// What waits for one that is turned off is not sent any more.
func (s *Service) Change(ctx context.Context, ref Ref, name *string, enabled *bool) error {
	return s.edit(ctx, ref, func(q *dbq.Queries, d dbq.PushDevice) error {
		if name != nil {
			if d.Name = strings.TrimSpace(*name); !isName(d.Name) {
				return ErrInvalid
			}
		}
		if enabled != nil {
			d.Enabled = *enabled
			if err := q.CancelPushes(ctx, d.ID); err != nil {
				return err
			}
		}
		return q.ChangePushDevice(ctx, dbq.ChangePushDeviceParams{ID: d.ID, Name: d.Name, Enabled: d.Enabled})
	})
}

// Delete takes a device away.
func (s *Service) Delete(ctx context.Context, ref Ref) error {
	return s.edit(ctx, ref, func(q *dbq.Queries, d dbq.PushDevice) error { return q.DeletePushDevice(ctx, d.ID) })
}

// Test has a device show a notification now, whether or not it is on and the user is there.
func (s *Service) Test(ctx context.Context, ref Ref) (Result, error) {
	var to dbq.PushDevice
	err := s.edit(ctx, ref, func(q *dbq.Queries, d dbq.PushDevice) error {
		now := s.Clock.Now()
		before := now.Add(-testEvery)
		n, err := q.TestPushDevice(ctx, dbq.TestPushDeviceParams{ID: d.ID, Now: &now, Before: &before})
		if err == nil && n == 0 {
			err = ErrTooSoon
		}
		to = d
		return err
	})
	if err != nil {
		return "", err
	}
	all, err := s.Devices(ctx)
	if err != nil {
		return "", err
	}
	for _, d := range all {
		if d.ID != to.ID {
			continue
		}
		if !d.Reaches {
			break
		}
		r, _ := s.send(ctx, to, notification{Test: true}, time.Minute)
		return r, pgx.BeginFunc(context.WithoutCancel(ctx), s.Pool, func(tx pgx.Tx) error {
			return s.record(context.WithoutCancel(ctx), tx, to, r)
		})
	}
	return "", ErrChanged
}
