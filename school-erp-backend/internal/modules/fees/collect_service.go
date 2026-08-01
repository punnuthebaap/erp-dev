package fees

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/school-erp/backend/internal/httpx"
	"github.com/school-erp/backend/internal/modules/ledger"
)

// Invoicing and collection.
//
// Everything here posts through ledger.Service.Post. Nothing writes
// ledger_entries directly, and nothing edits a posting after the fact — a
// correction is a cancellation that posts a reversal, so both the mistake and
// its fix stay on the record a parent may already hold a printout of.

// WithLedger wires the posting service in. Kept as a setter rather than a
// constructor argument so stage 3's fee-plan endpoints, which move no money,
// need no ledger at all.
func (s *Service) WithLedger(l *ledger.Service) *Service {
	s.ledger = l
	return s
}

var errNoLedger = errors.New("fees: ledger service not wired")

// ─── invoicing ───────────────────────────────────────────────────────────────

// GenerateInvoices raises one term's bills.
//
// Idempotent by construction: a live invoice already exists for (assignment,
// term) is a skip, not an error, enforced by a partial unique index rather than
// by this loop remembering to check. Running it twice over the same section is a
// no-op, which is the only safe behaviour for something a fee office will run
// again when it is not sure the first run worked.
func (s *Service) GenerateInvoices(ctx context.Context, tx pgx.Tx, actor *httpx.Actor,
	req GenerateInvoicesRequest) (*GenerateResult, error) {

	if s.ledger == nil {
		return nil, errNoLedger
	}

	term, err := s.repo.Term(ctx, tx, req.TermID)
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.Invalid("Unknown fee term", map[string]string{"term_id": "not_found"})
	}
	if err != nil {
		return nil, err
	}

	// The branch filter is the actor's scope where they have one, and the request
	// otherwise. A branch-scoped clerk cannot bill another campus however they
	// fill in the body.
	branchFilter := httpx.BranchFilter(actor, "fee.manage")
	if branchFilter == nil {
		branchFilter = req.BranchID
	}

	billables, err := s.repo.Billables(ctx, tx, term.SessionID, term.ID,
		branchFilter, req.SectionID, req.ClassID, req.StudentID)
	if err != nil {
		return nil, err
	}

	terms, err := s.repo.TermsByID(ctx, tx, term.SessionID)
	if err != nil {
		return nil, err
	}

	out := &GenerateResult{TermName: term.Name, DryRun: req.DryRun}
	unpublished := map[string]struct{}{}

	for _, b := range billables {
		if b.AlreadyBilled {
			out.Skipped++
			continue
		}
		// Billing from a draft structure is refused for the whole reason publishing
		// exists: the amounts could still change, and an invoice must not.
		// Refused per student rather than failing the run, so one unpublished plan
		// does not block a whole school's April billing.
		if !b.IsPublished {
			out.Unpublished++
			unpublished[b.StructureName] = struct{}{}
			continue
		}

		demand, err := s.demandForAssignment(ctx, tx, b, terms)
		if err != nil {
			return nil, err
		}

		td := termOf(demand, term.ID)
		if td == nil || !td.Gross.IsPositive() {
			// Nothing charged for this term on this plan — a one-time admission fee
			// structure in Term 3, say. Not an error and not an invoice.
			continue
		}

		out.TotalBilled += td.Net
		if req.DryRun {
			out.Issued++
			continue
		}

		if _, err := s.issueInvoice(ctx, tx, b, term, *td, req.IssueDate, actor); err != nil {
			return nil, err
		}
		out.Issued++
	}

	// Reported by name so the office knows which plans to go and publish, rather
	// than being told "7 refused" with no way to act on it.
	for name := range unpublished {
		out.Unpublishing = append(out.Unpublishing, name)
	}
	out.NoStructure = 0
	return out, nil
}

// demandForAssignment computes what one student owes, reusing stage 3's pure
// arithmetic so a bill and the demand screen can never disagree.
func (s *Service) demandForAssignment(ctx context.Context, tx pgx.Tx, b Billable,
	terms map[uuid.UUID]Term) (*Demand, error) {

	items, err := s.repo.StructureItems(ctx, tx, b.StructureID)
	if err != nil {
		return nil, err
	}
	assignment, err := s.repo.AssignmentForEnrollment(ctx, tx, b.EnrollmentID)
	if err != nil {
		return nil, err
	}
	d := ComputeDemand(items, assignment.Concessions, terms)
	return &d, nil
}

func termOf(d *Demand, termID uuid.UUID) *TermDue {
	for i := range d.Terms {
		if d.Terms[i].TermID == termID {
			return &d.Terms[i]
		}
	}
	return nil
}

// issueInvoice writes one invoice, its lines, and the posting that makes it real.
func (s *Service) issueInvoice(ctx context.Context, tx pgx.Tx, b Billable, term *Term,
	td TermDue, issueDate string, actor *httpx.Actor) (*Invoice, error) {

	inv := Invoice{
		BranchID:     b.BranchID,
		StudentID:    b.StudentID,
		SessionID:    term.SessionID,
		AssignmentID: b.AssignmentID,
		EnrollmentID: b.EnrollmentID,
		TermID:       term.ID,
		TermName:     term.Name,
		Sequence:     term.Sequence,
		IssueDate:    issueDate,
		DueDate:      term.DueDate,
		Gross:        td.Gross,
		Concession:   td.Concession,
		Net:          td.Net,
	}

	id, issued, err := s.repo.CreateInvoice(ctx, tx, inv, &actor.UserID)
	if err != nil {
		if isDuplicateKey(err) {
			// Two clerks generating at once. The partial unique index is the real
			// guard; this turns it into a clear answer rather than a 500.
			return nil, httpx.NewError(http.StatusConflict, "already_invoiced",
				"An invoice for this term already exists for this student")
		}
		return nil, err
	}
	inv.ID = id
	// The row decided the date; the posting follows it rather than re-deriving
	// one from a second clock.
	inv.IssueDate = issued

	// Head accounts are frozen onto the line at issue: a school re-pointing
	// "Transport" at a different income account in November must not change what
	// April's invoice says it earned.
	accounts, err := s.headAccounts(ctx, tx)
	if err != nil {
		return nil, err
	}

	lines := make([]InvoiceLine, 0, len(td.Lines))
	for _, l := range td.Lines {
		if !l.Gross.IsPositive() {
			continue
		}
		line := InvoiceLine{
			FeeHeadID:   l.HeadID,
			HeadCode:    l.HeadCode,
			HeadName:    l.HeadName,
			AccountCode: accounts[l.HeadID],
			Gross:       l.Gross,
			Concession:  l.Concession,
			Net:         l.Net,
		}
		if line.AccountCode == "" {
			line.AccountCode = ledger.AccFeeIncome
		}
		if err := s.repo.AddInvoiceLine(ctx, tx, id, line); err != nil {
			return nil, err
		}
		lines = append(lines, line)
	}

	txnID, err := s.ledger.Post(ctx, tx, s.dated(InvoicePosting(inv, lines), inv.IssueDate, actor))
	if err != nil {
		return nil, err
	}
	if err := s.repo.SetInvoiceTxn(ctx, tx, id, txnID); err != nil {
		return nil, err
	}
	inv.LedgerTxnID = &txnID
	inv.Lines = lines
	return &inv, nil
}

// headAccounts maps each fee head to the account its money is earned in. A
// refundable head is forced to the liability account regardless of what the
// head row says, because a caution deposit booked as income overstates revenue
// in a way nobody notices until the money has to be given back.
func (s *Service) headAccounts(ctx context.Context, tx pgx.Tx) (map[uuid.UUID]string, error) {
	heads, err := s.repo.ListHeads(ctx, tx, false)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]string, len(heads))
	for _, h := range heads {
		code := h.IncomeAccountCode
		if h.IsRefundable {
			code = ledger.AccSecurityDeposit
		}
		out[h.ID] = code
	}
	return out, nil
}

// dated stamps a posting with the effective date and the acting user. A school
// catching up on last month's billing wants the original date in its books, so
// the date comes from the request rather than from the clock.
func (s *Service) dated(p ledger.Posting, date string, actor *httpx.Actor) ledger.Posting {
	if actor != nil {
		id := actor.UserID
		p.CreatedBy = &id
	}
	if d, err := parseDate(date); err == nil {
		p.Date = d
	}
	return p
}

// CancelInvoice reverses a bill raised in error.
//
// Refused once anything has been paid against it: cancelling an invoice a parent
// has money on would leave that money pointing at nothing. Cancel the receipt
// first — which is the honest order of events anyway.
func (s *Service) CancelInvoice(ctx context.Context, tx pgx.Tx, actor *httpx.Actor,
	id uuid.UUID, reason string) (*Invoice, error) {

	if s.ledger == nil {
		return nil, errNoLedger
	}

	inv, err := s.repo.GetInvoice(ctx, tx, id, httpx.BranchFilter(actor, "fee.manage"))
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if inv.Status != "issued" {
		return nil, httpx.NewError(http.StatusConflict, "already_cancelled",
			"This invoice has already been cancelled")
	}
	if inv.Paid.IsPositive() {
		return nil, httpx.NewError(http.StatusConflict, "invoice_has_payments",
			"Money has been received against this invoice. Cancel the receipt first, then cancel the invoice.")
	}

	if inv.LedgerTxnID != nil {
		if _, err := s.ledger.Reverse(ctx, tx, *inv.LedgerTxnID,
			"Invoice cancelled: "+reason, &actor.UserID); err != nil {
			return nil, err
		}
	}
	if err := s.repo.CancelInvoice(ctx, tx, id, reason); err != nil {
		return nil, err
	}
	return s.repo.GetInvoice(ctx, tx, id, nil)
}

// ─── collection ──────────────────────────────────────────────────────────────

// Collect records a payment and issues its receipt.
//
// The order matters: the receipt number is consumed, the payment row is written,
// the allocations are written, and only then is the posting made — all inside
// the request's single transaction, so a failure anywhere leaves no receipt
// number burnt and no half-recorded payment. There is no state in which a parent
// has a receipt the ledger does not know about.
func (s *Service) Collect(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, req CollectRequest) (*Payment, error) {
	if s.ledger == nil {
		return nil, errNoLedger
	}
	if !req.Amount.IsPositive() {
		return nil, httpx.Invalid("The amount received must be more than zero",
			map[string]string{"amount": "must_be_positive"})
	}

	// A retried online payment replays its original receipt rather than issuing a
	// second one for the same money.
	if req.IdempotencyKey != "" {
		existing, err := s.repo.PaymentByIdempotencyKey(ctx, tx, req.IdempotencyKey)
		if err == nil {
			return existing, nil
		}
		if !errors.Is(err, ErrNotFound) {
			return nil, err
		}
	}

	branchFilter := httpx.BranchFilter(actor, "fee.collect")
	branchID, studentName, admissionNo, err := s.repo.StudentBranch(ctx, tx, req.StudentID, branchFilter)
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	sessionID, err := activeSession(ctx, tx)
	if err != nil {
		return nil, err
	}

	mode, err := s.repo.PaymentMode(ctx, tx, req.PaymentModeID, &branchID)
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.Invalid("Unknown payment mode",
			map[string]string{"payment_mode_id": "not_found"})
	}
	if err != nil {
		return nil, err
	}
	if !mode.IsActive {
		return nil, httpx.Invalid(
			fmt.Sprintf("%s is no longer accepted at this branch", mode.Name),
			map[string]string{"payment_mode_id": "inactive"})
	}
	// Required exactly when the school's own configuration says so, rather than
	// by a list of mode codes in Go that would go stale the moment a school adds
	// its own.
	if mode.RequiresReference && strings.TrimSpace(req.Reference) == "" {
		return nil, httpx.Invalid(
			fmt.Sprintf("%s payments need a reference number", mode.Name),
			map[string]string{"reference": "required"})
	}

	if err := s.repo.EnsureSettings(ctx, tx, branchID); err != nil {
		return nil, err
	}
	settings, err := s.repo.Settings(ctx, tx, branchID)
	if err != nil {
		return nil, err
	}

	dues, err := s.repo.Outstanding(ctx, tx, req.StudentID, sessionID)
	if err != nil {
		return nil, err
	}

	policy := Policy{
		AllowPartPayment: settings.AllowPartPayment,
		AllowOutOfOrder:  settings.AllowOutOfOrder,
	}

	var (
		parts   []Allocation
		advance ledger.Money
	)
	if len(req.Allocations) > 0 {
		parts, advance, err = ValidateAllocations(req.Amount, req.Allocations, dues, policy)
		if err != nil {
			return nil, allocationError(err)
		}
	} else {
		parts, advance = AutoAllocate(req.Amount, dues)
		// Auto-allocation can still land on a part payment — ₹3,000 against a
		// ₹5,000 instalment — and a school that forbids that means it however the
		// split was arrived at.
		if !policy.AllowPartPayment {
			if err := assertNoPartPayment(parts, dues); err != nil {
				return nil, allocationError(err)
			}
		}
	}

	pay := Payment{
		BranchID:      branchID,
		StudentID:     req.StudentID,
		StudentName:   studentName,
		AdmissionNo:   admissionNo,
		SessionID:     sessionID,
		ReceiptDate:   req.ReceiptDate,
		PaymentModeID: mode.ID,
		ModeCode:      mode.Code,
		ModeName:      mode.Name,
		AccountCode:   mode.AccountCode,
		Amount:        req.Amount,
		Advance:       advance,
		Reference:     strings.TrimSpace(req.Reference),
		Remarks:       strings.TrimSpace(req.Remarks),
	}
	for _, p := range parts {
		pay.Allocated += p.Amount
	}

	if pay.ReceiptNo, err = s.nextReceiptNo(ctx, tx, branchID, sessionID, settings); err != nil {
		return nil, err
	}

	id, receiptDate, err := s.repo.CreatePayment(ctx, tx, pay, req.IdempotencyKey, &actor.UserID)
	if err != nil {
		if isDuplicateKey(err) {
			return nil, httpx.NewError(http.StatusConflict, "duplicate_payment",
				"This payment has already been recorded")
		}
		return nil, err
	}
	pay.ID = id
	// The receipt row decided the date; the posting follows it, so the money
	// never lands in a different month from the receipt that proves it.
	pay.ReceiptDate = receiptDate

	for _, p := range parts {
		if err := s.repo.AddAllocation(ctx, tx, id, p.InvoiceID, p.Amount); err != nil {
			return nil, allocationWriteError(err)
		}
	}

	txnID, err := s.ledger.Post(ctx, tx, s.dated(PaymentPosting(pay), pay.ReceiptDate, actor))
	if err != nil {
		return nil, err
	}
	if err := s.repo.SetPaymentTxn(ctx, tx, id, txnID); err != nil {
		return nil, err
	}

	return s.repo.GetPayment(ctx, tx, id, nil)
}

// assertNoPartPayment refuses an auto-allocated split that would leave an
// instalment half paid at a school that does not allow it.
func assertNoPartPayment(parts []Allocation, dues []Outstanding) error {
	balance := make(map[uuid.UUID]ledger.Money, len(dues))
	for _, d := range dues {
		balance[d.InvoiceID] = d.Balance
	}
	for _, p := range parts {
		if p.Amount < balance[p.InvoiceID] {
			return fmt.Errorf("%w (%s needs %s)", ErrPartPayment, p.TermName, balance[p.InvoiceID])
		}
	}
	return nil
}

// nextReceiptNo builds the branch's next receipt number from its own format.
func (s *Service) nextReceiptNo(ctx context.Context, tx pgx.Tx, branchID, sessionID uuid.UUID,
	settings *Settings) (string, error) {

	seq, err := s.repo.NextReceiptSeq(ctx, tx, branchID)
	if err != nil {
		return "", err
	}
	session, err := s.repo.SessionName(ctx, tx, sessionID)
	if err != nil {
		return "", err
	}
	branch, err := s.repo.BranchCode(ctx, tx, branchID)
	if err != nil {
		return "", err
	}
	return FormatReceiptNo(settings.ReceiptFormat, ReceiptTokens{
		Prefix:  settings.ReceiptPrefix,
		Session: session,
		Branch:  branch,
		Seq:     seq,
		Pad:     settings.ReceiptSeqPad,
	}), nil
}

// CancelPayment voids a receipt and reverses its posting.
//
// The payment row stays, marked cancelled, carrying both transaction ids. A
// deleted receipt would leave a gap in a numbered sequence that an auditor reads
// as concealment — and the database refuses the delete anyway.
func (s *Service) CancelPayment(ctx context.Context, tx pgx.Tx, actor *httpx.Actor,
	id uuid.UUID, reason string) (*Payment, error) {

	if s.ledger == nil {
		return nil, errNoLedger
	}

	pay, err := s.repo.GetPayment(ctx, tx, id, httpx.BranchFilter(actor, "fee.collect"))
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if pay.Status != "posted" {
		return nil, httpx.NewError(http.StatusConflict, "already_cancelled",
			"Receipt "+pay.ReceiptNo+" has already been cancelled")
	}
	if pay.LedgerTxnID == nil {
		return nil, fmt.Errorf("payment %s has no posting to reverse", id)
	}

	reversalID, err := s.ledger.Reverse(ctx, tx, *pay.LedgerTxnID,
		"Receipt "+pay.ReceiptNo+" cancelled: "+reason, &actor.UserID)
	if err != nil {
		return nil, err
	}
	if err := s.repo.CancelPayment(ctx, tx, id, reversalID, reason); err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, httpx.ErrNotFound
		}
		return nil, err
	}
	return s.repo.GetPayment(ctx, tx, id, nil)
}

// ─── reads ───────────────────────────────────────────────────────────────────

// Account is everything the collection screen needs in one call: the invoices,
// the receipts so far, and the branch's own policy so the form can be built from
// data rather than from rules baked into the UI.
func (s *Service) Account(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, studentID uuid.UUID) (*StudentAccount, error) {
	if err := s.assertVisible(ctx, tx, actor, studentID); err != nil {
		return nil, err
	}

	branchID, name, admissionNo, err := s.repo.StudentBranch(ctx, tx, studentID,
		httpx.BranchFilter(actor, "fee.read"))
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	sessionID, err := activeSession(ctx, tx)
	if err != nil {
		return nil, err
	}

	acc := &StudentAccount{
		StudentID: studentID, StudentName: name, AdmissionNo: admissionNo, BranchID: branchID,
	}
	if acc.Invoices, err = s.repo.StudentInvoices(ctx, tx, studentID, sessionID); err != nil {
		return nil, err
	}
	if acc.Payments, err = s.repo.StudentPayments(ctx, tx, studentID, sessionID); err != nil {
		return nil, err
	}

	if err := s.repo.EnsureSettings(ctx, tx, branchID); err != nil {
		return nil, err
	}
	settings, err := s.repo.Settings(ctx, tx, branchID)
	if err != nil {
		return nil, err
	}
	acc.AllowPartPayment = settings.AllowPartPayment
	acc.AllowOutOfOrder = settings.AllowOutOfOrder

	for _, inv := range acc.Invoices {
		if inv.Status != "issued" {
			continue
		}
		acc.Billed += inv.Net
		acc.Paid += inv.Paid
		acc.Outstanding += inv.Outstanding
	}
	for _, p := range acc.Payments {
		if p.Status == "posted" {
			acc.Advance += p.Advance
		}
	}

	// Late fees are shown per overdue invoice so a clerk can quote a figure. They
	// are an estimate: nothing is charged until the R8 engine raises it.
	for i := range acc.Invoices {
		if !acc.Invoices[i].IsOverdue {
			continue
		}
		capValue := ledger.Money(0)
		if settings.LateFeeCap != nil {
			capValue = *settings.LateFeeCap
		}
		acc.Invoices[i].LateFeeEstimated = EstimateLateFee(settings.LateFeeMode,
			settings.LateFeeValue, capValue,
			acc.Invoices[i].Outstanding, acc.Invoices[i].DaysPastDue)
	}
	return acc, nil
}

// Passbook is a student's account as the ledger sees it.
func (s *Service) Passbook(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, studentID uuid.UUID) (*Passbook, error) {
	if err := s.assertVisible(ctx, tx, actor, studentID); err != nil {
		return nil, err
	}
	_, name, admissionNo, err := s.repo.StudentBranch(ctx, tx, studentID,
		httpx.BranchFilter(actor, "fee.read"))
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	pb := &Passbook{StudentID: studentID, StudentName: name, AdmissionNo: admissionNo}
	if pb.Entries, err = s.repo.PassbookEntries(ctx, tx, studentID); err != nil {
		return nil, err
	}
	for _, e := range pb.Entries {
		pb.TotalBilled += e.Charge
		pb.TotalPaid += e.Credit
	}
	pb.Balance = pb.TotalBilled - pb.TotalPaid
	return pb, nil
}

func (s *Service) Invoice(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, id uuid.UUID) (*Invoice, error) {
	inv, err := s.repo.GetInvoice(ctx, tx, id, httpx.BranchFilter(actor, "fee.read"))
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	// A parent may only fetch their own child's invoice; out of scope is a 404,
	// not a 403, so ids cannot be probed.
	if err := s.assertVisible(ctx, tx, actor, inv.StudentID); err != nil {
		return nil, err
	}
	return inv, nil
}

// Receipt is one payment, with everything a printout needs.
func (s *Service) Receipt(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, id uuid.UUID) (*Payment, error) {
	pay, err := s.repo.GetPayment(ctx, tx, id, httpx.BranchFilter(actor, "fee.read"))
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := s.assertVisible(ctx, tx, actor, pay.StudentID); err != nil {
		return nil, err
	}
	return pay, nil
}

// Dues is a staff report: it crosses every family in a branch and carries
// guardian phone numbers.
//
// A parent holds fee.read with 'own' scope, and BranchFilter answers that with
// their *branch* rather than with nothing — so applying it alone would have
// shown one parent every other family's outstanding fees. Refused explicitly
// here. The per-student endpoints stay open to them; a register does not.
func (s *Service) Dues(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, f DuesFilter) (*DuesReport, error) {
	if err := httpx.DenyOwnScope(actor, "fee.read"); err != nil {
		return nil, err
	}
	if f.SessionID == nil {
		sid, err := activeSession(ctx, tx)
		if err != nil {
			return nil, err
		}
		f.SessionID = &sid
	}
	if scoped := httpx.BranchFilter(actor, "fee.read"); scoped != nil {
		f.BranchID = scoped
	}
	return s.repo.Dues(ctx, tx, f)
}

// DayBook is every receipt a branch issued today, so it is staff-only for the
// same reason Dues is.
func (s *Service) DayBook(ctx context.Context, tx pgx.Tx, actor *httpx.Actor,
	branchID *uuid.UUID, date string) (*DayBook, error) {

	if err := httpx.DenyOwnScope(actor, "fee.read"); err != nil {
		return nil, err
	}
	id, err := httpx.ResolveWriteBranch(ctx, tx, actor, branchID, "fee.read")
	if err != nil {
		return nil, err
	}
	return s.repo.DayBook(ctx, tx, id, date)
}

// ─── error translation ───────────────────────────────────────────────────────

// allocationError turns the pure package's sentinel errors into the HTTP answers
// a counter clerk can act on. The rules live in collect.go with no knowledge of
// HTTP; the mapping lives here.
func allocationError(err error) error {
	switch {
	case errors.Is(err, ErrPartPayment):
		return httpx.NewError(http.StatusConflict, "part_payment_not_allowed", err.Error())
	case errors.Is(err, ErrOutOfOrder):
		return httpx.NewError(http.StatusConflict, "out_of_order_payment", err.Error())
	case errors.Is(err, ErrOverAllocate):
		return httpx.Invalid("An allocation is more than that instalment is for",
			map[string]string{"allocations": "over_allocated"})
	case errors.Is(err, ErrOverPayment):
		return httpx.Invalid("The allocations add up to more than the amount received",
			map[string]string{"allocations": "exceeds_amount"})
	case errors.Is(err, ErrUnknownDue):
		return httpx.Invalid("That instalment is not outstanding for this student",
			map[string]string{"allocations": "unknown_invoice"})
	default:
		return httpx.Invalid(err.Error(), map[string]string{"allocations": "invalid"})
	}
}

// allocationWriteError translates the database's own guard. The deferred
// constraint trigger fires at commit, so this covers the race two clerks can
// still lose even after the checks above passed.
func allocationWriteError(err error) error {
	if err != nil && strings.Contains(err.Error(), "would be over-paid") {
		return httpx.NewError(http.StatusConflict, "invoice_over_paid",
			"That instalment was paid by someone else a moment ago. Reload and try again.")
	}
	return err
}
