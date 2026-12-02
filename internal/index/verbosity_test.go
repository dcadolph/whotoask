package index

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/dcadolph/whotoask/internal/connector"
)

// TestBusyOwnerOutranksPassingMention verifies the person who owns a topic wins
// no matter how much else they say. A term's weight is capped, so an uncapped
// length normalizer would eventually divide an explicit topic tag below a
// single passing mention, which would mean the more work someone does, the
// worse they rank on the thing they own. That is the opposite of what whotoask
// is for, so it is pinned here at volumes far past anything realistic.
func TestBusyOwnerOutranksPassingMention(t *testing.T) {
	t.Parallel()
	for _, volume := range []int{1, 5, 10, 15, 30, 60, 120} {
		t.Run(fmt.Sprintf("owner talks %dx", volume), func(t *testing.T) {
			t.Parallel()
			recs := []connector.Record{
				{
					Kind: connector.KindPerson, Email: "owner@x.com", Name: "Owner",
					Topics: []string{"billing"}, Source: "org-csv",
				},
				{
					Kind: connector.KindPerson, Email: "bystander@x.com", Name: "Bystander",
					Source: "org-csv",
				},
				{
					Kind: connector.KindPerson, Email: "bystander@x.com",
					Text: "billing", Source: "slack",
				},
			}
			// A company of ordinary people sets the average profile length the
			// normalizer divides by. Without them the busy owner would be the
			// average and nothing would ever look verbose.
			chatter := func(who string, times int) {
				for i := range times {
					recs = append(recs, connector.Record{
						Kind: connector.KindPerson, Email: who, Source: "slack",
						Text: fmt.Sprintf("deploy pipeline dashboard latency %d %s",
							i, strings.Repeat("standup notes and release chatter ", 8)),
					})
				}
			}
			for p := range 30 {
				who := fmt.Sprintf("person%d@x.com", p)
				recs = append(recs, connector.Record{
					Kind: connector.KindPerson, Email: who, Name: fmt.Sprintf("Person %d", p),
					Source: "org-csv",
				})
				chatter(who, 1)
			}
			chatter("bystander@x.com", 1)
			// The owner is the busiest person in the company, and none of the
			// extra talk is about billing.
			chatter("owner@x.com", volume)

			ix := New()
			ix.Build(recs)
			ix.Canonicalize()

			hits := ix.Search("billing", 5)
			if len(hits) == 0 {
				t.Fatal("no result for the owner's own topic")
			}
			if got := string(hits[0].Person.ID); got != "owner@x.com" {
				var order []string
				for _, h := range hits {
					order = append(order, fmt.Sprintf("%s=%.4f", h.Person.ID, h.Score))
				}
				t.Errorf("top result = %s, want the topic owner: %s", got, strings.Join(order, " "))
			}
		})
	}
}

// heldCompany builds a company where one person holds "audit-trail" at
// ownerItems pieces of work and carries otherSubjects more subjects at the same
// depth, each of holders people holds it at holderItems pieces and nothing
// else, and thirty ordinary people set the average profile.
func heldCompany(ownerItems, otherSubjects, holders, holderItems int) *Index {
	var recs []connector.Record
	work := func(who, topic string, items int) {
		for range items {
			recs = append(recs, connector.Record{
				Kind: connector.KindPerson, Email: who, Name: who,
				Topics: []string{topic}, Source: "jira",
			})
		}
	}
	work("owner@x.com", "audit-trail", ownerItems)
	for s := range otherSubjects {
		work("owner@x.com", fmt.Sprintf("zone%d-part%d", s, s), ownerItems)
	}
	for h := range holders {
		work(fmt.Sprintf("holder%d@x.com", h), "audit-trail", holderItems)
	}
	for p := range 30 {
		work(fmt.Sprintf("person%d@x.com", p), fmt.Sprintf("desk%d-shelf%d", p, p), 4)
	}
	ix := New()
	ix.Build(recs)
	ix.Canonicalize()
	return ix
}

// TestHeavyOwnerOutranksLightHolders verifies that among people whose weight
// on a subject is past the cap, the one who did the most work on it is named
// first, however much else they carry. The verbosity discount once divided the
// compressed weight, which cost the owner seven times their weight where the
// cap on the normalizer promises 1.75, so every light holder with little else
// on record ranked above the person who did the work.
func TestHeavyOwnerOutranksLightHolders(t *testing.T) {
	t.Parallel()
	tests := []struct {
		OwnerItems    int
		OtherSubjects int
		Holders       int
		HolderItems   int
	}{{ // Test 0: The subject is all the owner does.
		OwnerItems: 14, OtherSubjects: 0, Holders: 8, HolderItems: 4,
	}, { // Test 1: The owner holds a few more subjects.
		OwnerItems: 14, OtherSubjects: 5, Holders: 8, HolderItems: 4,
	}, { // Test 2: The owner holds many more subjects.
		OwnerItems: 14, OtherSubjects: 20, Holders: 8, HolderItems: 4,
	}, { // Test 3: The owner is the busiest person by far.
		OwnerItems: 14, OtherSubjects: 60, Holders: 8, HolderItems: 4,
	}, { // Test 4: The weights the sample company plants.
		OwnerItems: 49, OtherSubjects: 20, Holders: 17, HolderItems: 11,
	}, { // Test 5: Years of work against a season of it.
		OwnerItems: 300, OtherSubjects: 20, Holders: 3, HolderItems: 40,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			ix := heldCompany(test.OwnerItems, test.OtherSubjects, test.Holders, test.HolderItems)
			hits := ix.Search("audit trail", 0)
			if len(hits) != test.Holders+1 {
				t.Fatalf("matched %d people, want the owner and %d holders", len(hits), test.Holders)
			}
			rank := -1
			for i, h := range hits {
				if h.Person.ID == "owner@x.com" {
					rank = i
				}
			}
			if rank != 0 {
				t.Errorf("top result = %s at %.4f, want the owner, who ranked %d of %d at %.4f",
					hits[0].Person.ID, hits[0].Score, rank+1, len(hits), hits[rank].Score)
			}
		})
	}
}

// TestBusyPersonNeedsMoreThanTheDiscount verifies the verbosity discount still
// bites past the cap. Somebody whose profile is far larger than average and
// whose work on the subject is only a little more than a focused holder's
// ranks below that holder, so volume elsewhere never wins a subject. They rank
// above once their work on it exceeds the holder's by more than the discount.
func TestBusyPersonNeedsMoreThanTheDiscount(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantTop     string
		BusyItems   int
		HolderItems int
	}{{ // Test 0: A quarter more work loses to the discount.
		BusyItems: 5, HolderItems: 4, WantTop: "holder0@x.com",
	}, { // Test 1: Half as much again still loses.
		BusyItems: 6, HolderItems: 4, WantTop: "holder0@x.com",
	}, { // Test 2: Twice the work clears the discount.
		BusyItems: 8, HolderItems: 4, WantTop: "owner@x.com",
	}, { // Test 3: The discount still decides far past the cap.
		BusyItems: 20, HolderItems: 12, WantTop: "holder0@x.com",
	}, { // Test 4: Twice the work clears it there too.
		BusyItems: 24, HolderItems: 12, WantTop: "owner@x.com",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			ix := heldCompany(test.BusyItems, 20, 1, test.HolderItems)
			hits := ix.Search("audit trail", 0)
			if len(hits) != 2 {
				t.Fatalf("matched %d people, want two", len(hits))
			}
			if got := string(hits[0].Person.ID); got != test.WantTop {
				t.Errorf("top result = %s, want %s: %.4f against %.4f",
					got, test.WantTop, hits[0].Score, hits[1].Score)
			}
		})
	}
}

// TestSaturatedHoldsItsRules pins the shape of the term weight: plain BM25 up
// to the cap, one unbroken curve across it, more weight never scoring less, a
// larger profile never scoring more, the same ceiling whatever the weight, and
// past the cap a discount worth exactly norm in weight.
func TestSaturatedHoldsItsRules(t *testing.T) {
	t.Parallel()
	score := func(w, norm float64) float64 {
		sat, div := saturated(w, norm)
		return sat * (bm25K1 + 1) / (sat + bm25K1*div)
	}
	for _, norm := range []float64{1, 1.2, 1.5, normCap} {
		t.Run(fmt.Sprintf("norm %.2f", norm), func(t *testing.T) {
			t.Parallel()
			edge := termWeightCap * norm
			if sat, div := saturated(edge, norm); sat != edge || div != norm {
				t.Errorf("saturated(%v, %v) = %v, %v, want the weight and norm untouched at the cap",
					edge, norm, sat, div)
			}
			below, above := score(edge, norm), score(edge*(1+1e-9), norm)
			if math.Abs(above-below) > 1e-8 {
				t.Errorf("the curve breaks at the cap: %v then %v", below, above)
			}
			prev := 0.0
			for w := 0.05; w < 5000; w *= 1.07 {
				got := score(w, norm)
				if got <= prev {
					t.Fatalf("weight %v scores %v, no more than the %v a smaller weight scored",
						w, got, prev)
				}
				if got >= bm25K1+1 {
					t.Fatalf("weight %v scores %v, at or past the ceiling of %v", w, got, bm25K1+1)
				}
				if alone := score(w, 1); got > alone {
					t.Fatalf("weight %v scores %v at norm %v, more than the %v it scores undiscounted",
						w, got, norm, alone)
				}
				if want := score(w/norm, 1); w > edge && math.Abs(got-want) > 1e-12 {
					t.Fatalf("weight %v at norm %v scores %v, want %v, the score of weight over norm",
						w, norm, got, want)
				}
				prev = got
			}
		})
	}
}
