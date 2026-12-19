package botapi

// wave4-misc: error texts of the wave 4 "misc" methods, checked against
// telegram-bot-api (Client.cpp) and TDLib. Applied after the shared tables
// (file order: errors.go, errors_chat.go, errors_misc.go, errors_small.go),
// so only markers no other table defines belong here.

var apiMiscErrorTexts = map[string]apiErrorText{
	// A closed forum topic: Telegram passes the server code through.
	"TOPIC_CLOSED": {0, "TOPIC_CLOSED"},
}

var apiMiscMethodErrorTexts = map[string]map[string]apiErrorText{}

func init() {
	for marker, entry := range apiMiscErrorTexts {
		apiErrorTexts[marker] = entry
	}
	for marker, byMethod := range apiMiscMethodErrorTexts {
		target, ok := apiMethodErrorTexts[marker]
		if !ok {
			target = map[string]apiErrorText{}
			apiMethodErrorTexts[marker] = target
		}
		for method, entry := range byMethod {
			target[method] = entry
		}
	}
}
