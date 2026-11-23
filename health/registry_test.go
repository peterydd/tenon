package health_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/peterydd/tenon/health"
)

func TestReadinessReportsAllChecks(t *testing.T) {
	r := health.NewRegistry()
	if err := r.Register("database", func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	cacheErr := errors.New("cache unavailable")
	if err := r.Register("cache", func(context.Context) error { return cacheErr }); err != nil {
		t.Fatal(err)
	}
	report := r.Readiness(context.Background())
	if report.Status != health.StatusDown || report.Checks["database"].Status != health.StatusUp || !errors.Is(report.Checks["cache"].Err, cacheErr) {
		t.Fatalf("unexpected report: %#v", report)
	}
}

func TestBeginShutdownMakesReadinessFailWithoutCallingChecks(t *testing.T) {
	r := health.NewRegistry()
	called := false
	if err := r.Register("database", func(context.Context) error { called = true; return nil }); err != nil {
		t.Fatal(err)
	}
	r.BeginShutdown()
	report := r.Readiness(context.Background())
	if report.Status != health.StatusDown || called {
		t.Fatalf("report=%#v called=%v", report, called)
	}
	if r.Liveness().Status != health.StatusUp {
		t.Fatal("liveness must remain up while process is running")
	}
}

func TestReadinessReturnsDownWhenShutdownBeginsDuringCheck(t *testing.T) {
	r := health.NewRegistry()
	started := make(chan struct{})
	release := make(chan struct{})
	if err := r.Register("database", func(context.Context) error {
		close(started)
		<-release
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	reportCh := make(chan health.Report, 1)
	go func() {
		reportCh <- r.Readiness(context.Background())
	}()
	<-started
	r.BeginShutdown()
	close(release)
	report := <-reportCh
	if report.Status != health.StatusDown {
		t.Fatalf("Readiness() status = %q, want down", report.Status)
	}
}

func TestRegisterRejectsDuplicateName(t *testing.T) {
	r := health.NewRegistry()
	check := func(context.Context) error { return nil }
	if err := r.Register("database", check); err != nil {
		t.Fatal(err)
	}
	if err := r.Register("database", check); err == nil {
		t.Fatal("Register() error = nil for duplicate name")
	}
}

func TestReadinessPassesCanceledContextToChecks(t *testing.T) {
	r := health.NewRegistry()
	if err := r.Register("database", func(ctx context.Context) error { return ctx.Err() }); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	report := r.Readiness(ctx)
	if report.Status != health.StatusDown || !errors.Is(report.Checks["database"].Err, context.Canceled) {
		t.Fatalf("unexpected report: %#v", report)
	}
}

func TestRegisterAndReadinessAreRaceFree(t *testing.T) {
	r := health.NewRegistry()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for index := 0; index < 10; index++ {
			name := fmt.Sprintf("check-%d", index)
			if err := r.Register(name, func(context.Context) error { return nil }); err != nil {
				t.Errorf("Register() error = %v", err)
			}
		}
	}()
	for index := 0; index < 10; index++ {
		_ = r.Readiness(context.Background())
	}
	<-done
}
