package seed

import (
	"context"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"helpdesk-ai/internal/auth"
	"helpdesk-ai/internal/models"
	"helpdesk-ai/internal/store"
	"helpdesk-ai/internal/testutil"
)

func TestSeedIsIdempotent(t *testing.T) {
	auth.BcryptCost = bcrypt.MinCost
	st := store.New(testutil.NewDB(t))
	ctx := context.Background()

	sum, err := Run(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Users != len(Accounts) || sum.Articles != len(Articles) || sum.Tickets != len(Tickets) {
		t.Fatalf("first run = %+v", sum)
	}
	sum, err = Run(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if sum != (Summary{}) {
		t.Fatalf("second run created %+v", sum)
	}

	staff, err := st.UserByEmail(ctx, "staff@helpdesk.local")
	if err != nil || staff.Role != models.RoleStaff || !auth.CheckPassword(staff.PasswordHash, StaffPassword) {
		t.Fatalf("staff = %+v, %v", staff, err)
	}
	ids, err := st.PendingTriage(ctx, 100)
	if err != nil || len(ids) != len(Tickets) {
		t.Fatalf("pending tickets = %v, %v", ids, err)
	}
	res, err := st.SearchKB(ctx, "charged twice", 3)
	if err != nil || len(res) == 0 || res[0].Title != "Refunds for duplicate charges" {
		t.Fatalf("search = %+v, %v", res, err)
	}
}
