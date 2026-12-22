package customers

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/keycloak"
	"github.com/tobiasworkstech/truck_work/services/dispatch-svc/internal/invite"
)

type fakeRepo struct {
	gotID   uuid.UUID
	failRow bool
}

func (f *fakeRepo) Create(ctx context.Context, in CreateInput) (Customer, error) {
	return Customer{ID: uuid.New(), Name: in.Name}, nil
}
func (f *fakeRepo) CreateWithID(ctx context.Context, id uuid.UUID, in CreateInput) (Customer, error) {
	f.gotID = id
	if f.failRow {
		return Customer{}, errors.New("db down")
	}
	return Customer{ID: id, Name: in.Name}, nil
}
func (f *fakeRepo) Get(ctx context.Context, id uuid.UUID) (Customer, error) {
	return Customer{}, ErrNotFound
}
func (f *fakeRepo) List(ctx context.Context) ([]Customer, error)             { return nil, nil }
func (f *fakeRepo) ListPage(ctx context.Context, _ ListFilter) (Page, error) { return Page{}, nil }

type fakeIDP struct {
	sub         string
	provisioned *keycloak.ProvisionUserInput
	deleted     string
}

func (f *fakeIDP) ProvisionUser(ctx context.Context, in keycloak.ProvisionUserInput) (string, error) {
	f.provisioned = &in
	return f.sub, nil
}
func (f *fakeIDP) DeleteUser(ctx context.Context, userID string) error {
	f.deleted = userID
	return nil
}

func newSvc(repo customerRepo, idp Provisioner) *Service {
	s := &Service{repo: repo}
	if idp != nil {
		s.WithIdentity(idp, "http://localhost:8090/oauth/login")
	}
	return s
}

func TestOnboardLinksRowIDToSubWithCustomerRole(t *testing.T) {
	sub := uuid.New().String()
	repo := &fakeRepo{}
	idp := &fakeIDP{sub: sub}
	c, invite, err := newSvc(repo, idp).Onboard(context.Background(),
		OnboardInput{Name: "Acme Co", Email: "ops@acme.com"})
	if err != nil {
		t.Fatalf("Onboard: %v", err)
	}
	if c.ID.String() != sub || repo.gotID.String() != sub {
		t.Errorf("row id %s / %s not linked to sub %s", c.ID, repo.gotID, sub)
	}
	if idp.provisioned == nil || idp.provisioned.Role != "customer" {
		t.Errorf("expected role=customer, got %+v", idp.provisioned)
	}
	if invite == nil || invite.TempPassword == "" {
		t.Error("expected an invite with a temp password")
	}
}

func TestOnboardWithoutIdentityFallsBackToDBOnly(t *testing.T) {
	c, invite, err := newSvc(&fakeRepo{}, nil).Onboard(context.Background(),
		OnboardInput{Name: "Solo", Email: "solo@x.com"})
	if err != nil {
		t.Fatalf("Onboard: %v", err)
	}
	if invite != nil || c.Name != "Solo" {
		t.Errorf("dev fallback wrong: invite=%v name=%q", invite, c.Name)
	}
}

func TestOnboardCompensatesWhenRowWriteFails(t *testing.T) {
	sub := uuid.New().String()
	idp := &fakeIDP{sub: sub}
	_, _, err := newSvc(&fakeRepo{failRow: true}, idp).Onboard(context.Background(),
		OnboardInput{Name: "X", Email: "x@x.com"})
	if err == nil {
		t.Fatal("expected error on row-write failure")
	}
	if idp.deleted != sub {
		t.Errorf("orphan identity not cleaned up; deleted=%q want %s", idp.deleted, sub)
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
		OnboardInput{Name: "Acme Co", Email: "ops@acme.com", Phone: "+15559990000"}); err != nil {
		t.Fatalf("Onboard: %v", err)
	}
	if sink.sub.String() != sub || sink.email != "ops@acme.com" || sink.phone != "+15559990000" {
		t.Errorf("contact sink got sub=%s email=%q phone=%q, want sub=%s email=ops@acme.com phone=+15559990000",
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

// The invite is emailed with the right details, and a send failure must
// NOT fail onboarding — the admin SPA shows the invite as the fallback.
func TestOnboardEmailsInviteBestEffort(t *testing.T) {
	sub := uuid.New().String()
	sender := &fakeInviteSender{}
	svc := newSvc(&fakeRepo{}, &fakeIDP{sub: sub})
	svc.WithInvites(sender)

	_, inv, err := svc.Onboard(context.Background(),
		OnboardInput{Name: "Acme Co", Email: "ops@acme.com"})
	if err != nil {
		t.Fatalf("Onboard failed despite best-effort invite: %v", err)
	}
	if sender.n != 1 {
		t.Fatalf("invite sender called %d times, want 1", sender.n)
	}
	if sender.got.To != "ops@acme.com" || sender.got.TempPassword != inv.TempPassword || sender.got.Role != "customer" {
		t.Errorf("invite details = %+v, want to=ops@acme.com role=customer matching temp password", sender.got)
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
		OnboardInput{Name: "Acme Co", Email: "ops@acme.com"}); err == nil {
		t.Fatal("Onboard = nil error, want contact-write failure")
	}
	if idp.deleted != sub {
		t.Errorf("idp.deleted = %q, want %s (identity compensated)", idp.deleted, sub)
	}
}
