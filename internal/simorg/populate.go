package simorg

import (
	"fmt"
	"math/rand"
	"slices"
	"time"
)

// maxHeld is the most subjects a contributor is given. A team's widest subject
// still takes everyone, so nobody on a team is left holding nothing.
const maxHeld = 4

// heldSizes is how many people hold each of a team's added subjects, owner
// included, in list order and repeating. The team's last subject takes everyone,
// so the risk view finds a subject held by one person, one held by two, and the
// rest held by many.
var heldSizes = []int{1, 2, 5}

// contributorMessages is how many Slack messages a contributor writes in a
// subject's words. It stays far under what an owner writes, so the owner remains
// the answer.
const contributorMessages = 2

// Named edge cases planted in the big company, each read by a test.
const (
	// longName is wider than the window's list pane, so a clipped name shows.
	longName = "Maximiliano Bartholomew Montgomery-Katsopolis"
	// longNameTeam and untitledTeam are where those two people work.
	longNameTeam = "Growth"
	untitledTeam = "Insights"
	// departedManagerTeam is the team whose manager has left while their reports
	// still name them.
	departedManagerTeam = "Growth"
)

// newHireTeams are the teams that each have one person too new to have done
// work in any source, so a person with nothing on record is a planted case.
var newHireTeams = []string{"Devices", "Legal"}

// fillOut gives the rest of the company work. Every individual contributor holds
// one to four of the subjects added to their team, plus about one in five also
// holds one of a neighboring team's. A few people are left out on purpose and a
// few have left the company, each named by the rules above.
func (c *company) fillOut(rng *rand.Rand) {
	ts := int(time.Now().Unix()) - 50*24*3600
	give := func(idx, s int) {
		c.people[idx].topics = append(c.people[idx].topics, s)
		for range contributorMessages {
			ts += 600
			c.history[c.owners[s].channel] = append(c.history[c.owners[s].channel],
				slackMessageAt(c.people[idx].id, sentence(rng, fillers.Owner, subjects[s].Words), ts))
		}
	}
	c.markNewHires()

	var engineering, business []string
	for _, team := range teams {
		if len(c.addedSubjects(team)) == 0 {
			continue
		}
		if _, ok := titlesByTeam[team]; ok {
			business = append(business, team)
		} else {
			engineering = append(engineering, team)
		}
	}
	for _, team := range slices.Concat(engineering, business) {
		ics := c.contributors(team)
		list := c.addedSubjects(team)
		for k, s := range list {
			last := k == len(list)-1
			want := len(ics) + 1
			if !last {
				want = heldSizes[k%len(heldSizes)]
			}
			have := len(c.experts(s))
			for j := 0; j < len(ics) && have < want; j++ {
				idx := ics[(k*7+j)%len(ics)]
				if slices.Contains(c.people[idx].topics, s) || (!last && len(c.people[idx].topics) >= maxHeld) {
					continue
				}
				give(idx, s)
				have++
			}
		}
	}
	// Work crosses teams: some people also hold the widest subject of the next
	// team over in their part of the company.
	for _, group := range [][]string{engineering, business} {
		for i, team := range group {
			next := c.addedSubjects(group[(i+1)%len(group)])
			if len(group) < 2 || len(next) == 0 {
				continue
			}
			wide := next[len(next)-1]
			for p, idx := range c.contributors(team) {
				if p%5 == 2 && len(c.people[idx].topics) < maxHeld && !slices.Contains(c.people[idx].topics, wide) {
					give(idx, wide)
				}
			}
		}
	}
	c.markDepartures()
	c.castEdges()
	for s := range c.owners {
		c.owners[s].who = c.people[indexOf(c.people, c.owners[s].who)]
	}
}

// addedSubjects lists the subjects added for team, in subject order.
func (c *company) addedSubjects(team string) []int {
	var out []int
	for s := firstSubjects; s < len(c.owners); s++ {
		if subjectTeams[subjects[s].Topic] == team {
			out = append(out, s)
		}
	}
	return out
}

// manages reports whether anyone reports to the person at idx. A title cannot
// say it: "Workplace Manager" is a role on that team, not a team's manager.
func (c *company) manages(idx int) bool {
	for _, p := range c.people {
		if p.manager == c.people[idx].email {
			return true
		}
	}
	return false
}

// contributors lists the people on team who do the work: nobody reports to them
// and they are not a new hire.
func (c *company) contributors(team string) []int {
	var out []int
	for i, p := range c.people {
		if p.team == team && !p.newHire && !c.manages(i) {
			out = append(out, i)
		}
	}
	return out
}

// markNewHires picks, on each new hire team, the last contributor who holds
// nothing yet and whom no CODEOWNERS line names, and marks them new.
func (c *company) markNewHires() {
	named := make(map[int]bool)
	for s := range subjects {
		if s%5 == 0 {
			named[(s*13+3)%len(c.people)] = true
		}
	}
	for _, team := range newHireTeams {
		ics := c.contributors(team)
		for k := len(ics) - 1; k >= 0; k-- {
			idx := ics[k]
			if len(c.people[idx].topics) == 0 && !named[idx] && !c.ownsAny(idx) {
				c.people[idx].newHire = true
				break
			}
		}
	}
}

// ownsAny reports whether the person at idx owns some subject.
func (c *company) ownsAny(idx int) bool {
	for _, o := range c.owners {
		if o.who.email == c.people[idx].email {
			return true
		}
	}
	return false
}

// markDepartures closes four more accounts beside the kafka lag backup: the only
// person on record for a subject, a contributor on a widely held engineering
// subject, a contributor on a business subject, and a manager whose reports still
// name them.
func (c *company) markDepartures() {
	// The subject left with nobody is one held by its owner alone, and one no
	// CODEOWNERS line declares, since a declared person still counts as active.
	for _, team := range teams {
		list := c.addedSubjects(team)
		if _, biz := titlesByTeam[team]; biz || len(list) < 2 {
			continue
		}
		if s := list[0]; s%5 != 0 && s%7 != 3 {
			c.people[indexOf(c.people, c.owners[s].who)].deactivated = true
			break
		}
	}
	for _, team := range []string{"Infrastructure", "Finance"} {
		list := c.addedSubjects(team)
		if len(list) == 0 {
			continue
		}
		wide := list[len(list)-1]
		for _, p := range c.experts(wide)[1:] {
			idx := indexOf(c.people, p)
			if !c.ownsAny(idx) && !c.people[idx].deactivated {
				c.people[idx].deactivated = true
				break
			}
		}
	}
	for i := range c.people {
		if c.people[i].team == departedManagerTeam && c.manages(i) {
			c.people[i].deactivated = true
			break
		}
	}
}

// castEdges plants a name too long for the list pane and a person with no title,
// each on a contributor who holds subjects, so both show on a full person page.
// A contributor manages nobody, so changing the email strands no report.
func (c *company) castEdges() {
	pick := func(team string) int {
		ics := c.contributors(team)
		for k := len(ics) / 2; k < len(ics); k++ {
			idx := ics[k]
			if len(c.people[idx].topics) > 0 && !c.ownsAny(idx) && !c.people[idx].deactivated {
				return idx
			}
		}
		return -1
	}
	if idx := pick(longNameTeam); idx >= 0 {
		c.people[idx].name = longName
		c.people[idx].email = fmt.Sprintf("maximiliano.montgomery-katsopolis%d@example.com", idx)
	}
	if idx := pick(untitledTeam); idx >= 0 {
		c.people[idx].title = ""
	}
}
