package invoice

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"github.com/go-pdf/fpdf"
	"github.com/tobiasworkstech/truck_work/pkg/objstore"
)

// Bundled brand mark — the same 1024×1024 PNG the Flutter apps use as
// their app icon. Embedded so the binary is self-contained and we
// don't have to ship the file separately into a container image.
//
//go:embed logo.png
var logoPNG []byte

// PhotoFetcher pulls photo bytes from MinIO at PDF-generation time.
// invoice-svc shares the same `tickets` bucket as ticket-svc.
type PhotoFetcher interface {
	Get(ctx context.Context, key string) (io.ReadCloser, string, int64, error)
}

// PDFOptions controls render behaviour. Pass nil to fall back to defaults
// (text-only — useful when MinIO isn't reachable from this service).
type PDFOptions struct {
	Fetcher PhotoFetcher
}

// GeneratePDF renders a customer-facing invoice with full job + ticket detail
// and inline photos. Falls back gracefully when sub-resources are missing
// (e.g. the invoice has no job, or the ticket has no photos).
func GeneratePDF(ctx context.Context, enriched EnrichedInvoice, opts *PDFOptions) ([]byte, error) {
	inv := enriched.Invoice

	pdf := fpdf.New("P", "mm", "A4", "")
	pdf.SetMargins(15, 18, 15)
	pdf.SetAutoPageBreak(true, 18)
	pdf.AddPage()

	// ----------------------------------------------------------- masthead
	// Brand mark on the left. The fpdf API needs a registered image
	// (any name) before it can be placed; we register once per render.
	// `tp=PNG` skips fpdf's content-sniff and `IsScaled=false` keeps
	// the rendered size in mm rather than the file's pixel dims.
	const logoName = "truckwork-logo"
	pdf.RegisterImageOptionsReader(
		logoName,
		fpdf.ImageOptions{ImageType: "PNG", ReadDpi: true},
		bytes.NewReader(logoPNG),
	)
	const logoX = 15.0
	const logoY = 14.0
	const logoSize = 22.0
	pdf.ImageOptions(
		logoName, logoX, logoY, logoSize, logoSize, false,
		fpdf.ImageOptions{ImageType: "PNG"}, 0, "",
	)

	// Title + address sit to the right of the logo.
	const textX = logoX + logoSize + 4
	pdf.SetXY(textX, logoY+2)
	pdf.SetFont("Arial", "B", 22)
	pdf.SetTextColor(20, 30, 50)
	pdf.CellFormat(0, 12, "INVOICE", "", 1, "L", false, 0, "")
	pdf.SetX(textX)
	pdf.SetFont("Arial", "", 10)
	pdf.SetTextColor(110, 120, 140)
	pdf.CellFormat(0, 5, "Truck Work | 123 Dispatch Way, Chicago IL 60601", "", 1, "L", false, 0, "")

	// Top-right meta block (anchored via SetXY so it sits beside the heading)
	pdf.SetXY(120, 18)
	pdf.SetFont("Arial", "B", 10)
	pdf.SetTextColor(20, 30, 50)
	pdf.CellFormat(35, 6, "Invoice #", "", 0, "L", false, 0, "")
	pdf.SetFont("Arial", "", 10)
	pdf.CellFormat(0, 6, inv.ID.String()[:8], "", 1, "L", false, 0, "")
	pdf.SetX(120)
	pdf.SetFont("Arial", "B", 10)
	pdf.CellFormat(35, 6, "Issued", "", 0, "L", false, 0, "")
	pdf.SetFont("Arial", "", 10)
	pdf.CellFormat(0, 6, inv.CreatedAt.UTC().Format("2006-01-02"), "", 1, "L", false, 0, "")
	pdf.SetX(120)
	pdf.SetFont("Arial", "B", 10)
	pdf.CellFormat(35, 6, "Status", "", 0, "L", false, 0, "")
	pdf.SetFont("Arial", "", 10)
	switch strings.ToLower(inv.Status) {
	case "paid":
		pdf.SetTextColor(20, 130, 60)
	case "overdue", "payment_returned":
		pdf.SetTextColor(180, 30, 30)
	default:
		pdf.SetTextColor(170, 120, 30)
	}
	pdf.CellFormat(0, 6, strings.ToUpper(strings.ReplaceAll(inv.Status, "_", " ")), "", 1, "L", false, 0, "")
	pdf.SetTextColor(30, 30, 30)

	pdf.Ln(6)
	drawDivider(pdf)

	// ----------------------------------------------------------- parties
	pdf.Ln(4)
	pdf.SetFont("Arial", "B", 10)
	pdf.SetTextColor(110, 120, 140)
	pdf.CellFormat(90, 5, "BILLED TO", "", 0, "L", false, 0, "")
	pdf.CellFormat(0, 5, "ASSIGNED TO", "", 1, "L", false, 0, "")
	pdf.SetTextColor(30, 30, 30)
	pdf.SetFont("Arial", "B", 12)
	pdf.CellFormat(90, 7, partyLine(enriched.Customer, "Unknown customer"), "", 0, "L", false, 0, "")
	pdf.CellFormat(0, 7, partyLine(enriched.Driver, "Unassigned"), "", 1, "L", false, 0, "")
	pdf.SetFont("Arial", "", 9)
	pdf.SetTextColor(140, 140, 140)
	pdf.CellFormat(90, 5, partyID(enriched.Customer, inv.CustomerID), "", 0, "L", false, 0, "")
	pdf.CellFormat(0, 5, partyID(enriched.Driver, nil), "", 1, "L", false, 0, "")
	pdf.SetTextColor(30, 30, 30)
	pdf.Ln(4)

	// ----------------------------------------------------------- job card
	if job := enriched.Job; job != nil {
		drawSectionTitle(pdf, "Trip detail")
		drawKeyVal(pdf, "Job ID", job.ID)
		drawKeyVal(pdf, "Pickup", addressLine(job.Pickup, job.PickupLat, job.PickupLng))
		drawKeyVal(pdf, "Dropoff", addressLine(job.Dropoff, job.DropoffLat, job.DropoffLng))
		if job.ScheduledAt != nil {
			drawKeyVal(pdf, "Scheduled", job.ScheduledAt.UTC().Format("2006-01-02 15:04 UTC"))
		}
		drawKeyVal(pdf, "Status", strings.ToUpper(strings.ReplaceAll(job.Status, "_", " ")))
		pdf.Ln(3)
	}

	// ----------------------------------------------------------- ticket card
	if t := enriched.Ticket; t != nil {
		drawSectionTitle(pdf, "Ticket / proof of delivery")
		drawKeyVal(pdf, "Ticket ID", t.ID)
		drawKeyVal(pdf, "Status", strings.ToUpper(strings.ReplaceAll(t.Status, "_", " ")))
		if miles, ok := t.DistanceMiles(); ok {
			km := miles * 1.609344
			drawKeyVal(pdf, "Distance", fmt.Sprintf("%.1f mi / %.1f km", miles, km))
		}
		if dur, ok := t.DurationLabel(); ok {
			drawKeyVal(pdf, "Est. duration", dur)
		}
		if t.CompletedAt != nil {
			drawKeyVal(pdf, "Completed", t.CompletedAt.UTC().Format("2006-01-02 15:04 UTC"))
		}
		if strings.TrimSpace(t.Notes) != "" {
			pdf.Ln(2)
			pdf.SetFont("Arial", "B", 10)
			pdf.SetTextColor(110, 120, 140)
			pdf.CellFormat(0, 5, "DRIVER NOTES", "", 1, "L", false, 0, "")
			pdf.SetTextColor(30, 30, 30)
			pdf.SetFont("Arial", "", 11)
			pdf.MultiCell(0, 5, latin1Safe(t.Notes), "", "L", false)
		}
		pdf.Ln(4)

		// Photos — render the inline grid only when we have a fetcher AND keys.
		if opts != nil && opts.Fetcher != nil && len(t.PhotoKeys) > 0 {
			drawPhotoGrid(pdf, opts.Fetcher, t.PhotoKeys)
		}
	}

	// ----------------------------------------------------------- amount table
	drawSectionTitle(pdf, "Amount due")
	pdf.SetFont("Arial", "B", 11)
	pdf.SetFillColor(245, 247, 250)
	pdf.CellFormat(130, 9, "Description", "1", 0, "L", true, 0, "")
	pdf.CellFormat(0, 9, "Amount", "1", 1, "R", true, 0, "")
	pdf.SetFont("Arial", "", 11)
	pdf.CellFormat(130, 9, descriptionLine(enriched), "1", 0, "L", false, 0, "")
	pdf.CellFormat(0, 9, fmt.Sprintf("$%.2f", inv.Amount), "1", 1, "R", false, 0, "")
	pdf.SetFont("Arial", "B", 11)
	pdf.CellFormat(130, 9, "Total", "1", 0, "R", false, 0, "")
	pdf.CellFormat(0, 9, fmt.Sprintf("$%.2f", inv.Amount), "1", 1, "R", false, 0, "")

	// ----------------------------------------------------------- footer
	pdf.SetY(-22)
	pdf.SetFont("Arial", "I", 8)
	pdf.SetTextColor(140, 140, 140)
	pdf.CellFormat(0, 4, fmt.Sprintf("Generated %s | Truck Work invoice %s", time.Now().UTC().Format("2006-01-02 15:04 UTC"), inv.ID), "", 1, "L", false, 0, "")

	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ---------------------------- small render helpers ----------------------------

func drawDivider(pdf *fpdf.Fpdf) {
	pdf.SetDrawColor(220, 224, 232)
	x, y := pdf.GetXY()
	w, _ := pdf.GetPageSize()
	pdf.Line(15, y, w-15, y)
	pdf.SetXY(x, y)
}

func drawSectionTitle(pdf *fpdf.Fpdf, label string) {
	pdf.SetFont("Arial", "B", 11)
	pdf.SetTextColor(20, 30, 50)
	pdf.CellFormat(0, 7, label, "", 1, "L", false, 0, "")
	pdf.SetDrawColor(220, 224, 232)
	x, y := pdf.GetXY()
	w, _ := pdf.GetPageSize()
	pdf.Line(15, y, w-15, y)
	pdf.SetXY(x, y+1)
	pdf.Ln(1)
}

func drawKeyVal(pdf *fpdf.Fpdf, label, value string) {
	pdf.SetFont("Arial", "B", 9)
	pdf.SetTextColor(110, 120, 140)
	pdf.CellFormat(35, 6, strings.ToUpper(label), "", 0, "L", false, 0, "")
	pdf.SetFont("Arial", "", 10)
	pdf.SetTextColor(30, 30, 30)
	pdf.CellFormat(0, 6, latin1Safe(value), "", 1, "L", false, 0, "")
}

// latin1Safe replaces UTF-8 punctuation that fpdf's default Arial font
// (a Latin-1 / Windows-1252 subset) can't represent and would otherwise
// render as mojibake — em-dashes typed by drivers came out as "â" in
// the customer-facing PDF. Anything still non-Latin-1 after the map is
// dropped; the original text is preserved everywhere else (admin UI,
// customer app, API responses) because the encoding limitation is
// purely a PDF rendering one.
func latin1Safe(s string) string {
	if s == "" {
		return s
	}
	repl := strings.NewReplacer(
		"—", "-", // em dash
		"–", "-", // en dash
		"−", "-", // minus sign
		"…", "...", // ellipsis
		"·", "-", // middle dot
		"•", "*", // bullet
		"’", "'", // right single quote
		"‘", "'", // left single quote
		"“", "\"", // left double quote
		"”", "\"", // right double quote
		" ", " ", // non-breaking space → regular space (U+00A0 IS Latin-1 so this is more for normalization)
		"→", "->", // right arrow
		"←", "<-", // left arrow
	)
	out := repl.Replace(s)
	// Strip anything still outside Latin-1 to keep fpdf happy. We use
	// '?' so the gap is visible in the PDF — much better than a sudden
	// "Â" that looks like data corruption.
	var b strings.Builder
	b.Grow(len(out))
	for _, r := range out {
		if r <= 0xFF {
			b.WriteRune(r)
		} else {
			b.WriteByte('?')
		}
	}
	return b.String()
}

func drawPhotoGrid(pdf *fpdf.Fpdf, fetcher PhotoFetcher, keys []string) {
	pdf.SetFont("Arial", "B", 10)
	pdf.SetTextColor(110, 120, 140)
	pdf.CellFormat(0, 5, fmt.Sprintf("PHOTOS (%d)", len(keys)), "", 1, "L", false, 0, "")
	pdf.SetTextColor(30, 30, 30)

	const (
		cols  = 3
		thumb = 58.0 // mm — width of each thumbnail
		gap   = 4.0
	)
	leftMargin := 15.0
	_, pageH := pdf.GetPageSize()
	bottomMargin := 18.0 // matches SetAutoPageBreak in GeneratePDF
	rowH := thumb * 0.75 // 4:3-ish aspect

	startX := leftMargin
	startY := pdf.GetY()

	for i, key := range keys {
		col := i % cols
		row := i / cols
		x := startX + float64(col)*(thumb+gap)
		y := startY + float64(row)*(rowH+gap)

		// Manual page-break — if the current row would overflow the printable
		// area, start a new page and re-anchor startY there. After the
		// rebase the current photo lands at the top of the new page; the
		// loop's row math still places subsequent photos correctly because
		// startY moves with us.
		if y+rowH > pageH-bottomMargin {
			pdf.AddPage()
			startY = pdf.GetY()
			y = startY
		}

		body, contentType, _, err := readPhoto(context.Background(), fetcher, key)
		if err != nil || body == nil || body.Len() == 0 {
			// Placeholder for missing/failed image — keeps the grid alignment.
			pdf.SetFillColor(240, 240, 245)
			pdf.Rect(x, y, thumb, rowH, "F")
			continue
		}

		imgType := imageTypeFromContentType(contentType, key)
		// Register the bytes under a key unique per-render so repeated PDFs
		// for the same invoice don't collide on fpdf's image cache.
		readerKey := fmt.Sprintf("photo-%d-%s", i, key)
		_ = pdf.RegisterImageOptionsReader(
			readerKey,
			fpdf.ImageOptions{ImageType: imgType, ReadDpi: false},
			body,
		)
		pdf.ImageOptions(readerKey, x, y, thumb, rowH, false,
			fpdf.ImageOptions{ImageType: imgType, ReadDpi: false}, 0, "")
	}

	// Advance the cursor past the grid so the next section doesn't overlap.
	// Use SetXY (not just SetY) to also reset the X position to the left margin
	// — fpdf otherwise keeps X wherever the last cell left it.
	rows := (len(keys) + cols - 1) / cols
	if rows < 1 {
		rows = 1
	}
	pdf.SetXY(leftMargin, startY+float64(rows)*(rowH+gap)+2)
}

func readPhoto(ctx context.Context, fetcher PhotoFetcher, key string) (*bytes.Buffer, string, int64, error) {
	rc, contentType, size, err := fetcher.Get(ctx, key)
	if err != nil {
		return nil, "", 0, err
	}
	defer rc.Close()
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, rc); err != nil {
		return nil, "", 0, err
	}
	return &buf, contentType, size, nil
}

func imageTypeFromContentType(ct, key string) string {
	switch {
	case strings.Contains(ct, "png"):
		return "PNG"
	case strings.Contains(ct, "gif"):
		return "GIF"
	case strings.Contains(ct, "jpeg"), strings.Contains(ct, "jpg"):
		return "JPG"
	}
	// Fall back to the file extension on the object key.
	switch strings.ToLower(strings.TrimPrefix(path.Ext(key), ".")) {
	case "png":
		return "PNG"
	case "gif":
		return "GIF"
	default:
		return "JPG"
	}
}

func partyLine(p *PartyView, fallback string) string {
	if p == nil || strings.TrimSpace(p.Name) == "" {
		return fallback
	}
	return latin1Safe(p.Name)
}

func partyID(p *PartyView, fallback *string) string {
	if p != nil && p.ID != "" {
		return p.ID
	}
	if fallback != nil {
		return *fallback
	}
	return ""
}

func addressLine(label string, lat, lng *float64) string {
	if lat != nil && lng != nil {
		return latin1Safe(fmt.Sprintf("%s  (%.5f, %.5f)", label, *lat, *lng))
	}
	return latin1Safe(label)
}

func descriptionLine(enriched EnrichedInvoice) string {
	if t := enriched.Ticket; t != nil {
		if miles, ok := t.DistanceMiles(); ok {
			return fmt.Sprintf("Trucking services - %.1f mi", miles)
		}
	}
	if enriched.Job != nil && enriched.Job.Pickup != "" && enriched.Job.Dropoff != "" {
		return fmt.Sprintf("Trucking services - %s to %s", enriched.Job.Pickup, enriched.Job.Dropoff)
	}
	return "Trucking services"
}

// objstoreFetcher adapts pkg/objstore to the PhotoFetcher contract.
type objstoreFetcher struct{ c *objstore.Client }

// NewObjstoreFetcher wraps an objstore.Client (already configured with the
// bucket) into a PhotoFetcher.
func NewObjstoreFetcher(c *objstore.Client) PhotoFetcher { return &objstoreFetcher{c: c} }

func (f *objstoreFetcher) Get(ctx context.Context, key string) (io.ReadCloser, string, int64, error) {
	return f.c.Get(ctx, key)
}
