package drivers

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/keycloak"
	"github.com/tobiasworkstech/truck_work/services/dispatch-svc/internal/invite"
)

// fakeRepo records CreateWithID calls and can be told to fail the row write.
type fakeRepo struct {
	createWithIDCalls int
	gotID             uuid.UUID
	failRow           bool
}

func (f *fakeRepo) Create(ctx context.Context, in CreateInput) (Driver, error) {
	return Driver{ID: uuid.New(), Name: in.Name, Status: "available"}, nil
}
func (f *fakeRepo) CreateWithID(ctx context.Context, id uuid.UUID, in CreateInput) (Driver, error) {
	f.createWithIDCalls++
	f.gotID = id
	if f.failRow {
		return Driver{}, errors.New("db down")
	}
	return Driver{ID: id, Name: in.Name, Status: "available"}, nil
}
func (f *fakeRepo) Get(ctx context.Context, id uuid.UUID) (Driver, error) {
	return Driver{}, ErrNotFound
}
func (f *fakeRepo) List(ctx context.Context) ([]Driver, error)               { return nil, nil }
func (f *fakeRepo) ListPage(ctx context.Context, _ ListFilter) (Page, error) { return Page{}, nil }
func (f *fakeRepo) SetDuty(context.Context, uuid.UUID, bool) (Driver, error) {
	return Driver{}, nil
}

// fakeIDP records provisioning + compensation, returning a fixed sub.
type fakeIDP struct {
	sub          string
	provisioned  *keycloak.ProvisionUserInput
	provisionErr error
	deleted      string
}

func (f *fakeIDP) ProvisionUser(ctx context.Context, in keycloak.ProvisionUserInput) (string, error) {
	f.provisioned = &in
	if f.provisionErr != nil {
		return "", f.provisionErr
	}
	return f.sub, nil
}
func (f *fakeIDP) DeleteUser(ctx context.Context, userID string) error {
	f.deleted = userID
	return nil
}

func newSvc(repo driverRepo, idp Provisioner) *Service {
	s := &Service{repo: repo}
	if idp != nil {
		s.WithIdentity(idp, "http://localhost:8090/oauth/login")
	}
	return s
}

// The whole point of onboarding: the drivers row id must equal the
// Keycloak sub, and the driver gets a one-time invite with the temp
// password + the "driver" role requested.
func TestOnboardLinksRowIDToKeycloakSub(t *testing.T) {
	sub := uuid.New().String()
	repo := &fakeRepo{}
	idp := &fakeIDP{sub: sub}
	svc := newSvc(repo, idp)

	d, invite, err := svc.Onboard(context.Background(), OnboardInput{Name: "John Doe", Email: "john@x.com"})
	if err != nil {
		t.Fatalf("Onboard: %v", err)
	}
	if d.ID.String() != sub {
		t.Errorf("driver id = %s, want it to equal the keycloak sub %s", d.ID, sub)
	}
	if repo.gotID.String() != sub {
		t.Errorf("CreateWithID got id %s, want sub %s", repo.gotID, sub)
	}
	if idp.provisioned == nil || idp.provisioned.Role != "driver" {
		t.Errorf("provisioned with role %+v, want driver", idp.provisioned)
	}
	if idp.provisioned.Email != "john@x.com" || idp.provisioned.FirstName != "John" || idp.provisioned.LastName != "Doe" {
		t.Errorf("provision input not mapped from name/email: %+v", idp.provisioned)
	}
	if invite == nil || invite.TempPassword == "" || invite.Username != "john@x.com" {
		t.Errorf("invite = %+v, want a temp password + username", invite)
	}
	if invite.LoginURL == "" {
		t.Error("invite should carry the login URL")
	}
}

// Without an identity provider (dev / auth off) onboarding must degrade
// to a plain DB record and no invite — never touch Keycloak.
func TestOnboardWithoutIdentityFallsBackToDBOnly(t *testing.T) {
	repo := &fakeRepo{}
	svc := newSvc(repo, nil)

	d, invite, err := svc.Onboard(context.Background(), OnboardInput{Name: "Jane", Email: "jane@x.com"})
	if err != nil {
		t.Fatalf("Onboard: %v", err)
	}
	if invite != nil {
		t.Error("dev fallback must not return an invite")
	}
	if d.Name != "Jane" {
		t.Errorf("driver name = %q, want Jane", d.Name)
	}
}

// If the row write fails after the Keycloak user is created, the orphan
// identity must be deleted (saga compensation) so a retry is clean.
func TestOnboardCompensatesWhenRowWriteFails(t *testing.T) {
	sub := uuid.New().String()
	repo := &fakeRepo{failRow: true}
	idp := &fakeIDP{sub: sub}
	svc := newSvc(repo, idp)

	_, _, err := svc.Onboard(context.Background(), OnboardInput{Name: "Bob", Email: "bob@x.com"})
	if err == nil {
		t.Fatal("expected an error when the row write fails")
	}
	if idp.deleted != sub {
		t.Errorf("orphan identity not cleaned up; deleted=%q want %s", idp.deleted, sub)
	}
}

// A provisioning failure must surface and never create a row.
func TestOnboardStopsWhenProvisionFails(t *testing.T) {
	repo := &fakeRepo{}
	idp := &fakeIDP{provisionErr: keycloak.ErrUserExists}
	svc := newSvc(repo, idp)

	_, _, err := svc.Onboard(context.Background(), OnboardInput{Name: "Dup", Email: "dup@x.com"})
	if !errors.Is(err, keycloak.ErrUserExists) {
		t.Fatalf("err = %v, want ErrUserExists", err)
	}
	if repo.createWithIDCalls != 0 {
		t.Error("no row should be created when provisioning fails")
	}
}

type fakeContactSink struct {
	sub          uuid.UUID
	email, phone string
	err          error
}

func (f *fakeContactSink) Upsert(_ context.Context, sub uuid.UUID, email, phone string) error {
	f.sub, f.email, f.phone = sub, email, phone
	return f.err
}

// Onboarding must persist the email AND phone under the Keycloak sub so
// notification-svc can resolve a deliverable address (email + SMS).
func TestOnboardRecordsContactInfo(t *testing.T) {
	sub := uuid.New().String()
	sink := &fakeContactSink{}
	svc := newSvc(&fakeRepo{}, &fakeIDP{sub: sub})
	svc.WithContacts(sink)

	if _, _, err := svc.Onboard(context.Background(),
		OnboardInput{Name: "John Doe", Email: "john@x.com", Phone: "+15551230000"}); err != nil {
		t.Fatalf("Onboard: %v", err)
	}
	if sink.sub.String() != sub || sink.email != "john@x.com" || sink.phone != "+15551230000" {
		t.Errorf("contact sink got sub=%s email=%q phone=%q, want sub=%s email=john@x.com phone=+15551230000",
			sink.sub, sink.email, sink.phone, sub)
	}
}

type fakeInviteSender struct {
	got invite.Details
	n   int
}

func (f *fakeInviteSender) Send(_ context.Context, d invite.Details) error {
	f.got = d
	f.n++
	return errors.New("smtp down") // even on failure, Onboard must succeed
}

// The invite email is emailed with the right details — and a send
// failure must NOT fail onboarding (the account exists; the admin SPA
// shows the invite as the fallback).
func TestOnboardEmailsInviteBestEffort(t *testing.T) {
	sub := uuid.New().String()
	sender := &fakeInviteSender{}
	svc := newSvc(&fakeRepo{}, &fakeIDP{sub: sub})
	svc.WithInvites(sender)

	_, inv, err := svc.Onboard(context.Background(),
		OnboardInput{Name: "John Doe", Email: "john@x.com"})
	if err != nil {
		t.Fatalf("Onboard failed despite best-effort invite: %v", err)
	}
	if sender.n != 1 {
		t.Fatalf("invite sender called %d times, want 1", sender.n)
	}
	if sender.got.To != "john@x.com" || sender.got.TempPassword != inv.TempPassword || sender.got.Role != "driver" {
		t.Errorf("invite details = %+v, want to=john@x.com role=driver matching temp password", sender.got)
	}
}

// A contact-write failure compensates the identity, same as a row-write
// failure — no orphaned Keycloak login.
func TestOnboardCompensatesWhenContactWriteFails(t *testing.T) {
	sub := uuid.New().String()
	idp := &fakeIDP{sub: sub}
	svc := newSvc(&fakeRepo{}, idp)
	svc.WithContacts(&fakeContactSink{err: errors.New("db down")})

	if _, _, err := svc.Onboard(context.Background(),
		OnboardInput{Name: "John Doe", Email: "john@x.com"}); err == nil {
		t.Fatal("Onboard = nil error, want contact-write failure")
	}
	if idp.deleted != sub {
		t.Errorf("idp.deleted = %q, want %s (identity compensated)", idp.deleted, sub)
	}
}
