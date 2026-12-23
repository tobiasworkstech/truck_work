package payout

import (
	"bytes"
	"fmt"

	"github.com/go-pdf/fpdf"
)

func money(cents int64) string {
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	return fmt.Sprintf("%s$%d.%02d", sign, cents/100, cents%100)
}

// settlementPDF renders the statement with the same content as the JSON.
func settlementPDF(s Settlement) ([]byte, error) {
	pdf := fpdf.New("P", "mm", "A4", "")
	// The core fonts are cp1252; anything else prints as a dot.
	text := pdf.UnicodeTranslatorFromDescriptor("")
	pdf.SetMargins(15, 18, 15)
	pdf.SetAutoPageBreak(true, 18)
	pdf.AddPage()

	line := func(style string, size float64, s string) {
		pdf.SetFont("Arial", style, size)
		pdf.MultiCell(0, size*0.55, text(s), "", "L", false)
	}
	row := func(style string, cells ...string) {
		pdf.SetFont("Arial", style, 9)
		for i, c := range cells {
			align := "L"
			if i >= 2 {
				align = "R"
			}
			pdf.CellFormat([]float64{40, 68, 36, 36}[i], 6, text(c), "B", 0, align, false, 0, "")
		}
		pdf.Ln(-1)
	}

	line("B", 18, "Truck Work - settlement statement")
	line("", 10, "Driver "+s.DriverID.String())
	line("", 10, "Period "+s.From+" to "+s.To)
	pdf.Ln(4)

	line("B", 12, "Paid payouts")
	row("B", "Paid", "Job", "Amount", "Expenses")
	for _, l := range s.Lines {
		job := "-"
		if l.JobID != nil {
			job = l.JobID.String()
		}
		row("", l.PaidAt.UTC().Format("2006-01-02 15:04 MST"), job, money(l.AmountCents), money(l.ExpensesCents))
	}
	if len(s.Lines) == 0 {
		line("", 9, "None in this period.")
	}
	pdf.Ln(4)

	line("B", 12, "Adjustments (recorded, not paid automatically)")
	for _, a := range s.Adjustments {
		line("", 9, a.Date+"   "+money(a.AmountCents)+"   "+a.Reason)
	}
	if len(s.Adjustments) == 0 {
		line("", 9, "None in this period.")
	}
	pdf.Ln(4)

	line("", 10, "Amounts: "+money(s.Totals.AmountCents))
	line("", 10, "Expenses: "+money(s.Totals.ExpensesCents))
	line("", 10, "Adjustments: "+money(s.Totals.AdjustmentsCents))
	line("B", 12, "Total: "+money(s.Totals.TotalCents))

	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		return nil, fmt.Errorf("render statement: %w", err)
	}
	return buf.Bytes(), nil
}
