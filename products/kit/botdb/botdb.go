// Package botdb is the one shared provisioning contract for the two
// Postgres domains (LAW-TENANT-02): one simple single-node Postgres for the main
// platform, one separate Postgres cluster per region for created bots.
// A bot instance is region-pinned: its database, role, Dragonfly keys
// and backups live only in its own region, and cross-region or
// cross-domain access is refused before any query runs.
package botdb

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

type Domain string

const (
	Platform Domain = "platform"
	Bots     Domain = "bots"
)

var (
	ErrWrongDomain = errors.New("botdb: wrong postgres domain")
	ErrWrongRegion = errors.New("botdb: wrong region")
	ErrInvalid     = errors.New("botdb: invalid")
)

var identRE = regexp.MustCompile(`^[a-z][a-z0-9-]{2,40}$`)
var regionRE = regexp.MustCompile(`^[a-z]{2}-[a-z]+-[0-9]$`)

// Endpoint is the single pooler/virtual endpoint of one cluster.
// Clients never name a node: failover happens behind this endpoint.
type Endpoint struct {
	Domain Domain
	Region string // bots domain only; platform is its own domain
	DSN    string // pooler endpoint DSN, never a node DSN
}

func (e Endpoint) validate() error {
	if e.Domain != Platform && e.Domain != Bots {
		return fmt.Errorf("%w: domain %q", ErrInvalid, e.Domain)
	}
	if e.Domain == Bots && !regionRE.MatchString(e.Region) {
		return fmt.Errorf("%w: bots endpoint needs a region like gb-london-1, got %q", ErrInvalid, e.Region)
	}
	u, err := url.Parse(e.DSN)
	if err != nil || u.Host == "" || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return fmt.Errorf("%w: endpoint dsn", ErrInvalid)
	}
	if u.Query().Has("host") || u.Query().Has("hostaddr") {
		return fmt.Errorf("%w: dsn host override refused", ErrInvalid)
	}
	return nil
}

// CheckPair refuses the old shape: platform and bots on one server,
// or a bots endpoint with no region pinning.
func CheckPair(platform, bots Endpoint) error {
	if err := platform.validate(); err != nil {
		return err
	}
	if err := bots.validate(); err != nil {
		return err
	}
	if platform.Domain != Platform || bots.Domain != Bots {
		return fmt.Errorf("%w: first endpoint must be platform, second bots", ErrWrongDomain)
	}
	pu, _ := url.Parse(platform.DSN)
	bu, _ := url.Parse(bots.DSN)
	if pu.Host == bu.Host {
		return fmt.Errorf("%w: platform and bots share endpoint host %s; two separate clusters required", ErrWrongDomain, pu.Host)
	}
	return nil
}

// Instance is one created bot, pinned to one region.
type Instance struct {
	ID     string // instance_id from the credential
	Region string
}

func (in Instance) names() (db, role string, err error) {
	if !identRE.MatchString(in.ID) {
		return "", "", fmt.Errorf("%w: instance id %q (lowercase, digits, dash only; no collision forms)", ErrInvalid, in.ID)
	}
	id := strings.ReplaceAll(in.ID, "-", "_")
	if !identRE.MatchString("bot-" + in.ID) {
		return "", "", fmt.Errorf("%w: instance id %q", ErrInvalid, in.ID)
	}
	if !regionRE.MatchString(in.Region) {
		return "", "", fmt.Errorf("%w: region %q", ErrInvalid, in.Region)
	}
	return "bot_" + id, "bot_" + id + "_app", nil
}

// ProvisionSQL creates the instance database and login role in the
// bots Postgres of the instance's own region only. The caller runs
// it against that region's pooler endpoint with the provisioner
// credential; this function refuses any other domain or region.
func ProvisionSQL(ep Endpoint, in Instance, passwordVerifier string) ([]string, error) {
	if err := ep.validate(); err != nil {
		return nil, err
	}
	if ep.Domain != Bots {
		return nil, fmt.Errorf("%w: bot instances are provisioned in the bots postgres, never the platform postgres", ErrWrongDomain)
	}
	if ep.Region != in.Region {
		return nil, fmt.Errorf("%w: instance pinned to %s, endpoint is %s", ErrWrongRegion, in.Region, ep.Region)
	}
	db, role, err := in.names()
	if err != nil {
		return nil, err
	}
	if !regexp.MustCompile(`^SCRAM-SHA-256\$[0-9]+:[A-Za-z0-9+/=]+\$[A-Za-z0-9+/=]+:[A-Za-z0-9+/=]+$`).MatchString(passwordVerifier) {
		return nil, fmt.Errorf("%w: per-instance SCRAM password verifier required, never plaintext", ErrInvalid)
	}
	owner := db + "_owner"
	return []string{
		fmt.Sprintf(`create role %s nologin nosuperuser nobypassrls nocreatedb nocreaterole`, owner),
		fmt.Sprintf(`create role %s login password '%s' nosuperuser nobypassrls nocreatedb nocreaterole noreplication connection limit 20`, role, passwordVerifier),
		fmt.Sprintf(`create database %s owner %s`, db, owner),
		fmt.Sprintf(`revoke all on database %s from public`, db),
		fmt.Sprintf(`grant connect on database %s to %s`, db, role),
		// runtime role gets DML only from migrations; it never owns
		// tables, so it cannot disable RLS or alter policies. RLS
		// policy binds to current_user mapping, not a client GUC:
		// create policy tenant on ... using (instance_id = (select instance_id from tenant_roles where role = current_user))
		//   with check (instance_id = (select instance_id from tenant_roles where role = current_user));
		// Forced RLS template applied by the instance migrations:
	}, nil
}

// GuardQuery is the pre-query check every bot store runs: credential
// domain and region must match the endpoint it is about to use.
func GuardQuery(ep Endpoint, in Instance) error {
	if ep.Domain != Bots {
		return fmt.Errorf("%w: a bot instance never queries the platform postgres", ErrWrongDomain)
	}
	if ep.Region != in.Region {
		return fmt.Errorf("%w: cross-region access refused (%s -> %s)", ErrWrongRegion, in.Region, ep.Region)
	}
	return ep.validate()
}

// BackupScope names where a backup may restore. Platform backups
// restore only into the platform cluster; a bot backup only into
// its own region's bots cluster, under its own instance.
type BackupScope struct {
	Domain     Domain
	Region     string
	InstanceID string
	SHA256     string // hash from the Telegram backup file caption
}

// VerifyHash checks the downloaded backup file against the hash in
// its Telegram caption before any restore (LAW-BACKUP-02).
func (s BackupScope) VerifyHash(fileSHA256 string) error {
	if len(s.SHA256) != 64 || len(fileSHA256) != 64 || s.SHA256 != fileSHA256 {
		return fmt.Errorf("%w: backup hash mismatch, restore refused", ErrInvalid)
	}
	return nil
}

func (s BackupScope) CheckRestore(ep Endpoint, in Instance) error {
	if s.Domain != Platform && s.Domain != Bots {
		return fmt.Errorf("%w: backup domain %q", ErrInvalid, s.Domain)
	}
	if s.Domain == Platform {
		if ep.Domain != Platform {
			return fmt.Errorf("%w: platform backup never restores into the bots postgres", ErrWrongDomain)
		}
		return nil
	}
	if err := GuardQuery(ep, in); err != nil {
		return err
	}
	if s.Region != in.Region || s.InstanceID != in.ID {
		return fmt.Errorf("%w: backup of %s/%s cannot restore into %s/%s", ErrWrongRegion, s.Region, s.InstanceID, in.Region, in.ID)
	}
	return nil
}

// DragonflyKey hash-tags keys by instance so one instance's keys
// stay in one cluster slot, in its own region's Dragonfly cluster
// behind that region's cache gateway (LAW-CACHE-01).
func DragonflyKey(in Instance, purpose string) (string, error) {
	if _, _, err := in.names(); err != nil {
		return "", err
	}
	if purpose == "" || !regexp.MustCompile(`^[a-z][a-z0-9_-]*$`).MatchString(purpose) {
		return "", fmt.Errorf("%w: purpose", ErrInvalid)
	}
	return fmt.Sprintf("{%s:%s}:%s", in.Region, in.ID, purpose), nil
}
