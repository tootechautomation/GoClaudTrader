package newswatch

import "regexp"

func words(list string) *regexp.Regexp { return regexp.MustCompile(`(?i)\b(` + list + `)\b`) }

var (
	// The powers whose fighting moves oil, rates and every market. Russia is left out: its
	// daily strikes on Ukraine would keep the watch on for good.
	powers = regexp.MustCompile(`\bUS\b|(?i)\bu\.s\.|\b(america|american|trump|pentagon|israel|israeli|iran|iranian|china|chinese|taiwan|nato)\b`)
	// Fighting that is under way, or reported as about to be.
	fighting = words(`airstrikes?|air strikes?|military strikes?|missile (attack|strike)s?|strikes? on|` +
		`(us|u\.s\.|israel|israeli|iran|china|joint|new|major|fresh) strikes?|(strikes?|struck|attacks?|bombs?|bombed|invades?) (iran|israel|taiwan)|` +
		`(announces?|launch(es|ed)?|resumes?) .{0,30}(strikes?|attacks?)|trump strikes|declares? war|invasion|invades?|locked and loaded|retaliat(es|ed|ion)|blockade`)
	// Looking back or talking it over, not news that anything new is happening.
	talk = words(`question whether|history|explainer|what experts|could affect|how|why|anxiety|exhausted|want lives|defensive|stock movers|bigger risk`)
)

// Escalation says whether a headline reports fighting between major powers starting,
// spreading or about to. Keywords are crude: expect some false alarms and some misses.
func Escalation(title string) bool {
	return powers.MatchString(title) && fighting.MatchString(title) && !talk.MatchString(title)
}
