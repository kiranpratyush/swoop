package loop

import (
	"regexp"
	"strings"

	"swoop/internal/speech"
)

var (
	verb = regexp.MustCompile(`^(open|close|expand|enlarge|shrink|resize|restore|revert|comment|uncomment|line|remove|change|write|print|down|up|launch|start|click|press|hit|scroll|type|go to|go back|save|rename|undo|redo|play|pause|resume|skip|next|previous|mute|unmute|` +
		`minimi[sz]e|maximi[sz]e|move|switch to|focus|show|hide|select|copy|paste|delete line|insert|create|add|search for|format|reload|refresh|volume|brightness|set|turn (on|off|up|down))\b`)
	// Words that ask for judgement, or point at something only the context explains.
	judgement = regexp.MustCompile(`\b(best|better|cheap\w*|fast\w*|good|right|which|what|why|how|who|when|should|could|compare|decide|choose|pick|recommend|suggest\w*|find out|figure|` +
		`plan|fix|solve|improve|refactor|summar\w*|explain|everything|all|each|every|same|usual|again|like (last|before)|earlier|if|unless|until|then|after|before|because|so that|form|` +
		`send|reply|email|message|post|buy|order|book|pay|delete (the|all|my|this)|appropriate|need)\b`)
)

var thorny = regexp.MustCompile(`\b(best|better|cheap\w*|fastest|which|why|should|compare|decide|recommend|suggest\w*|find (me|out)|figure|fix|book|buy|order|plan|summar\w*|look into|research)\b`)

// hard reports a request that calls for the planner whatever a cheaper model thinks of it.
func hard(said string) bool {
	s := speech.Clean(said)
	return len(strings.Fields(s)) > 25 || thorny.MatchString(s)
}

// Plain reports a request so direct that planning it could only cost time and money.
// It errs towards false; a plain job that goes badly still gets the planner's help.
func Plain(said string) bool {
	s := strings.TrimPrefix(speech.Clean(said), "claude ")
	return len(strings.Fields(s)) <= 11 && verb.MatchString(s) && !judgement.MatchString(s)
}
