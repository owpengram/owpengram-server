package botapi

// wantAPIDesc is the Telegram-style description a handler returns for a
// bare error code at the given status.
func wantAPIDesc(status int, code string) string {
	return telegramAPIError(status, code, "").Description
}
