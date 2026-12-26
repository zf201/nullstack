package users

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"example.com/app/internal/modules/users/internal/db"
	"example.com/app/internal/platform/apperr"
	"example.com/app/internal/settings"
)

// countMail counts a mail that somebody asks for, or refuses it. The limits keep the
// app from filling the mailbox of a stranger. The settings say what each is for.
//
// A limit for an address could keep its owner out while somebody else uses it up. So a
// browser in which the owner has signed in before has a limit of its own.
func (s *Service) countMail(ctx context.Context, email string, from Origin) error {
	if id, ok := s.knownBrowser(from.Known, email); ok {
		return s.count(ctx, "browser "+id, settings.SignInMailsPerPerson)
	}
	// In this order, because what one limit refuses does not count for the next. So one
	// person cannot use up the limit of an address, and asking for the same address
	// again and again does not use up the limit of a whole office.
	site, address := siteOf(from.Network), mailbox(email)
	for _, limit := range []struct {
		key  string
		most int32
	}{
		{"network " + site + " address " + address, settings.SignInMailsPerPerson},
		{"address " + address, settings.SignInMailsPerAddress},
		{"network " + from.Network, settings.SignInMailsPerNetwork},
		{"site " + site, settings.SignInMailsPerSite},
	} {
		if err := s.count(ctx, limit.key, limit.most); err != nil {
			return err
		}
	}
	return nil
}

// siteOf returns the /48 of an IPv6 network, because one customer can have all the
// networks in it. An IPv4 address stays as it is.
func siteOf(network string) string {
	prefix, err := netip.ParsePrefix(network)
	if err != nil {
		return network
	}
	return netip.PrefixFrom(prefix.Addr(), 48).Masked().String()
}

// mailbox returns one spelling for the addresses that lead to one mailbox: many servers
// ignore what stands after a plus, and Gmail also ignores dots. It is only for limits.
func mailbox(email string) string {
	at := strings.LastIndexByte(email, '@')
	name, domain := email[:at], email[at+1:]
	if tag := strings.IndexByte(name, '+'); tag > 0 {
		name = name[:tag]
	}
	if domain == "gmail.com" || domain == "googlemail.com" {
		name, domain = strings.ReplaceAll(name, ".", ""), "gmail.com"
	}
	return name + "@" + domain
}

// count adds one use to a limit, and returns an error once there are more than most in
// the period. The key is hashed, so the table has no addresses.
func (s *Service) count(ctx context.Context, key string, most int32) error {
	limit, err := db.New(s.pool).CountUse(ctx, db.CountUseParams{Key: s.keyed("limit", key), Period: settings.SignInMailPeriod})
	if err != nil || limit.Used <= most {
		return err
	}
	minutes, unit := int(limit.Wait/time.Minute)+1, "minutes"
	if minutes == 1 {
		unit = "minute"
	}
	return apperr.TooMany(fmt.Sprintf("You asked for too many codes. Try again in %d %s.", minutes, unit), limit.Wait)
}

// newKnown returns what a browser keeps to show that this address has signed in there.
// Each has its own, so that a copied one can use up the limit of one browser only.
func (s *Service) newKnown(email string) string {
	id := rand.Text()
	return id + "." + base64.RawURLEncoding.EncodeToString(s.keyed("browser", id+" "+email))
}

// knownBrowser reports whether known was made by newKnown for this address, and which
// browser it is. A cookie from somebody else, or none at all, is not known.
func (s *Service) knownBrowser(known, email string) (id string, ok bool) {
	id, proof, _ := strings.Cut(known, ".")
	sum, err := base64.RawURLEncoding.DecodeString(proof)
	return id, err == nil && hmac.Equal(sum, s.keyed("browser", id+" "+email))
}
