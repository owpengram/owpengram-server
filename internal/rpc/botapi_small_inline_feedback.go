package rpc

import "math/rand/v2"

// botAPIInlineFeedbackRoll draws a number in [0, 1000) for sampling
// chosen_inline_result (wave3-small); tests replace it.
var botAPIInlineFeedbackRoll = func() int { return rand.IntN(1000) }
