package writing

import "testing"

// A fix turns a few of a finding's words into a few others: a misspelt
// name, a capital, a number, a word to cut. Anything larger is
// rephrasing, which the writer does, and is refused.
func TestOnlySmallFixesWithinTheQuoteSurvive(t *testing.T) {
	quote := "secrets managers like Cyberark, Thycotic Server, and Hasicorp's Vault"
	got := CheckFixes(quote, []Fix{
		{From: "Hasicorp", To: "HashiCorp"},
		{From: "Cyberark", To: "CyberArk"},
		{From: "Thycotic Server", To: "Delinea Secret Server"},
		{From: "Vault", To: "Vault"},                                      // no change
		{From: "Consul", To: "Nomad"},                                     // not in the quote
		{From: "Hasicorp's Vault", To: "the secrets store everyone used"}, // rephrasing
		{From: "", To: "x"},
		{From: "Cyberark,", To: "CyberArk,\nand more"},
	}, "")
	if len(got) != 3 || got[0].To != "HashiCorp" || got[2].To != "Delinea Secret Server" {
		t.Fatalf("fixes: %+v", got)
	}
	cut := CheckFixes("it is really fast", []Fix{{From: "really ", To: ""}}, "")
	if len(cut) != 1 {
		t.Fatalf("a cut is a fix: %+v", cut)
	}
}

// A review's fix is the reviewer's own words, or it is not kept.
func TestAReviewsFixMustBeTheReviewersWords(t *testing.T) {
	comment := `"Hasicorp" should be HashiCorp, and "Cyberark" is styled CyberArk.`
	got := CheckFixes("Cyberark and Hasicorp", []Fix{{From: "Hasicorp", To: "HashiCorp"}, {From: "Cyberark", To: "Cyber-Ark"}}, comment)
	if len(got) != 1 || got[0].To != "HashiCorp" {
		t.Fatalf("only the reviewer's spelling: %+v", got)
	}
}

// Anchoring keeps a finding's fixes, checked against the draft's words.
func TestAnchorKeepsAFindingsFixes(t *testing.T) {
	got, _ := Anchor("We used Hasicorp's Vault.", []RawFinding{
		{Quote: "Hasicorp's Vault", Problem: "misspelt", Fixes: []Fix{{From: "Hasicorp", To: "HashiCorp"}, {From: "Consul", To: "x"}}},
	})
	if len(got) != 1 || len(got[0].Fixes) != 1 || got[0].Fixes[0].To != "HashiCorp" {
		t.Fatalf("anchored: %+v", got)
	}
}
