package botapi

import "net/http"

// dispatchSmall routes the wave3-small methods. It reports whether method was
// one of them.
func (h *handler) dispatchSmall(w http.ResponseWriter, r *http.Request, botID int64, method string) bool {
	switch method {
	case "close":
		h.closeBot(w, botID)
	case "editgeneralforumtopic", "closegeneralforumtopic", "reopengeneralforumtopic",
		"hidegeneralforumtopic", "unhidegeneralforumtopic":
		h.generalForumTopic(w, r, botID, method)
	default:
		return false
	}
	return true
}
