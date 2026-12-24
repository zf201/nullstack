package customers_test

import (
	"errors"
	"slices"
	"testing"

	"example.com/app/internal/modules/customers"
	"example.com/app/internal/platform/mail"
	"example.com/app/internal/platform/testkit"
)

func TestNewCustomerIsAnnounced(t *testing.T) {
	r := newRig(t)
	r.create(t, "ana")
	testkit.RunJob(t, r.jobs, "customers.created")
	want := mail.Message{To: "app@example.com", Subject: "New customer: ana", Text: "Name: ana\nEmail: ana@example.com\n"}
	if got := r.mail.Sent(); !slices.Equal(got, []mail.Message{want}) {
		t.Errorf("sent %+v, want %+v", got, want)
	}

	// The error makes the job run again later.
	r.mail.Err = errors.New("no server")
	if err := r.jobs.Run(t.Context(), "customers.created"); !errors.Is(err, r.mail.Err) {
		t.Errorf("without a mail server the job ends with %v, want %v", err, r.mail.Err)
	}
}

func TestDeletedCustomerIsNotAnnounced(t *testing.T) {
	r := newRig(t)
	if err := r.Delete(t.Context(), r.create(t, "ana").ID); err != nil {
		t.Fatal(err)
	}
	testkit.RunJob(t, r.jobs, "customers.created")
	if sent := r.mail.Sent(); len(sent) > 0 {
		t.Errorf("sent %+v, want nothing", sent)
	}
}

func TestCustomerIsSavedOnlyWithItsJob(t *testing.T) {
	r := newRig(t)
	// Without its worker, the job cannot be saved.
	s := customers.NewService(r.pool, testkit.Jobs(t, r.pool))
	if _, err := s.Create(t.Context(), customers.NewCustomer{Name: "Ana", Email: "ana@example.com"}); err == nil {
		t.Error("the job was saved without a worker")
	}
	if page, err := r.List(t.Context(), customers.CustomerFilter{}, ""); err != nil || len(page.Items) > 0 {
		t.Errorf("customers = %+v, %v; want none", page.Items, err)
	}
}
