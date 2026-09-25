package product

import (
	"testing"
	"time"

	"vngrocery/internal/domain"
)

func TestNormalizeCertificationsKeepsVerdictAcrossAHarmlessEdit(t *testing.T) {
	reviewedAt := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	existing := []domain.Certification{{
		CertID:           "cert-1",
		Kind:             domain.CertKindOCOP,
		Issuer:           "UBND tỉnh Lâm Đồng",
		CertificateNo:    "OCOP-2025-118",
		OCOPStars:        4,
		DocumentCID:      "bafy-doc",
		Status:           domain.CertStatusVerified,
		ReviewNote:       "Khớp với bản scan",
		ReviewedByUserID: "admin-1",
		ReviewedAt:       &reviewedAt,
	}}

	got, err := normalizeCertifications([]CertificationInput{{
		CertID:        "cert-1",
		Kind:          domain.CertKindOCOP,
		Issuer:        "UBND tỉnh Lâm Đồng",
		CertificateNo: "OCOP-2025-118",
		OCOPStars:     4,
		DocumentCID:   "bafy-doc",
		Name:          " Rau cải ngọt hữu cơ ", // only the free-text label moved
	}}, existing, time.Now())
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if got[0].Status != domain.CertStatusVerified {
		t.Fatalf("status = %q, want the verdict carried forward", got[0].Status)
	}
	if got[0].ReviewedByUserID != "admin-1" || got[0].ReviewedAt == nil {
		t.Fatalf("reviewer was dropped: %+v", got[0])
	}
	if got[0].Name != "Rau cải ngọt hữu cơ" {
		t.Fatalf("name = %q, want it trimmed", got[0].Name)
	}
}

func TestNormalizeCertificationsResetsVerdictWhenTheClaimChanges(t *testing.T) {
	existing := []domain.Certification{{
		CertID:        "cert-1",
		Kind:          domain.CertKindOCOP,
		Issuer:        "UBND tỉnh Lâm Đồng",
		CertificateNo: "OCOP-2025-118",
		OCOPStars:     3,
		DocumentCID:   "bafy-doc",
		Status:        domain.CertStatusVerified,
	}}

	// Same certificate, same document, three stars quietly turned into five.
	got, err := normalizeCertifications([]CertificationInput{{
		CertID:        "cert-1",
		Kind:          domain.CertKindOCOP,
		Issuer:        "UBND tỉnh Lâm Đồng",
		CertificateNo: "OCOP-2025-118",
		OCOPStars:     5,
		DocumentCID:   "bafy-doc",
	}}, existing, time.Now())
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if got[0].Status != domain.CertStatusPending {
		t.Fatalf("status = %q, want the upgraded claim sent back for review", got[0].Status)
	}
}

func TestNormalizeCertificationsRejectsBadClaims(t *testing.T) {
	issued := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	expires := issued.AddDate(0, -1, 0)

	cases := map[string][]CertificationInput{
		"unknown kind":      {{Kind: "ocorp"}},
		"ocop without star": {{Kind: domain.CertKindOCOP}},
		"ocop six stars":    {{Kind: domain.CertKindOCOP, OCOPStars: 6}},
		"other unnamed":     {{Kind: domain.CertKindOther}},
		"expiry before issue": {{
			Kind: domain.CertKindVietGAP, IssuedAt: &issued, ExpiresAt: &expires,
		}},
		"duplicate id": {
			{CertID: "dup", Kind: domain.CertKindVietGAP},
			{CertID: "dup", Kind: domain.CertKindOrganic},
		},
	}
	for name, inputs := range cases {
		if _, err := normalizeCertifications(inputs, nil, time.Now()); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestNormalizeCertificationsMintsIDsAndDefaultsToPending(t *testing.T) {
	got, err := normalizeCertifications([]CertificationInput{
		{Kind: domain.CertKindVietGAP, Issuer: "Trung tâm Chứng nhận"},
		{Kind: "  GlobalGAP  "},
	}, nil, time.Now())
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	if got[1].Kind != domain.CertKindGlobalGAP {
		t.Fatalf("kind = %q, want it lowercased and trimmed", got[1].Kind)
	}
	for _, cert := range got {
		if cert.CertID == "" {
			t.Error("certId was left empty, so the admin route could not address it")
		}
		if cert.Status != domain.CertStatusPending {
			t.Errorf("status = %q, want a new claim to start unverified", cert.Status)
		}
	}
	if got[0].CertID == got[1].CertID {
		t.Error("both labels got the same certId")
	}
}

func TestCertificationExpiryIsSeparateFromTheVerdict(t *testing.T) {
	now := time.Date(2026, 9, 26, 0, 0, 0, 0, time.UTC)
	lapsed := now.AddDate(0, 0, -1)

	open := domain.Certification{Status: domain.CertStatusVerified}
	if !open.Trusted(now) {
		t.Error("a verified certificate with no end date should be trusted")
	}

	stale := domain.Certification{Status: domain.CertStatusVerified, ExpiresAt: &lapsed}
	if !stale.Expired(now) || stale.Trusted(now) {
		t.Error("a lapsed certificate must not read as current")
	}
}
