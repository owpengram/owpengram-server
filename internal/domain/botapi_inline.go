package domain

// BotAPIInlineResult is a Bot API InlineQueryResult turned into the server's
// inline result. A cached_* result names its media by a Bot API location key
// ("photo:<id>:<size>" or "doc:<id>"), which the gateway resolves into
// Result.Media; web documents get their access hash there too.
type BotAPIInlineResult struct {
	Result      BotInlineResult
	LocationKey string
}

// BotAPIInlineAnswer is an answerInlineQuery call.
type BotAPIInlineAnswer struct {
	QueryID    int64
	Results    []BotAPIInlineResult
	CacheTime  int
	IsPersonal bool
	NextOffset string
	Gallery    bool
	SwitchPM   *BotInlineSwitchPM
	SwitchWeb  *BotInlineSwitchWebView
}
