package rpc

import (
	"bytes"
	"encoding/json"
	"hash/crc32"
	"strconv"

	"telesrv/internal/domain"
)

// money-screens: app config keys that follow the crypto Stars checkout,
// which the admin panel turns on and off at runtime (no restart), so they
// are laid over the cached help config on every help.getAppConfig.
//
//   - stars_usd_sell_rate_x1000: USD cents per 1000 Stars (desktop divides by
//     1000 for cents per Star; Web K computes usd = rate/1000 * stars/100).
//     Taken from the package with the lowest price per Star. Web K shows
//     "$NaN" without it; it is left out while crypto top-up is off (nothing
//     is sold, so there is no price).
//   - stars_gifts_enabled: gifting Stars to another user
//     (inputStorePaymentStarsGift) goes through the same crypto checkout, so
//     it is true exactly while crypto top-up is on.
//
// stars_usd_withdraw_rate_x1000 is deliberately never sent: clients use it
// only for "you will receive about $X" estimates for creators, and this
// server has no Stars withdrawal, so any value would promise a payout that
// does not exist. Clients keep their built-in defaults.
const (
	appConfigStarsSellRateKey     = "stars_usd_sell_rate_x1000"
	appConfigStarsGiftsEnabledKey = "stars_gifts_enabled"
)

// starsSellRateX1000 returns USD cents per 1000 Stars of the cheapest package
// per Star (rounded, at least 1), or 0 when there is no package.
func starsSellRateX1000(svc CryptoTopupService) int64 {
	if svc == nil {
		return 0
	}
	var bestStars, bestCents int64
	for _, p := range svc.Packages() {
		if p.Stars <= 0 || p.USDCents <= 0 {
			continue
		}
		// p is cheaper per Star when p.cents/p.stars < best.cents/best.stars.
		if bestStars == 0 || p.USDCents*bestStars < bestCents*p.Stars {
			bestStars, bestCents = p.Stars, p.USDCents
		}
	}
	if bestStars == 0 {
		return 0
	}
	rate := (bestCents*1000*2 + bestStars) / (2 * bestStars)
	if rate < 1 {
		rate = 1
	}
	return rate
}

// withCryptoStarsAppConfig lays the crypto checkout keys over cfg. Without a
// crypto service (tests, dev servers) cfg is returned unchanged. When the
// keys change the content, the hash moves by an offset derived from them, so
// cached clients refetch when the admin turns crypto payments on or off or
// changes the packages.
func withCryptoStarsAppConfig(cfg domain.AppConfig, svc CryptoTopupService) domain.AppConfig {
	if svc == nil {
		return cfg
	}
	values := make(map[string]json.RawMessage)
	if err := json.Unmarshal(cfg.JSON, &values); err != nil {
		return cfg
	}
	enabled := svc.Enabled()
	rate := int64(0)
	if enabled {
		rate = starsSellRateX1000(svc)
	}
	delete(values, appConfigStarsSellRateKey)
	if rate > 0 {
		values[appConfigStarsSellRateKey] = json.RawMessage(strconv.FormatInt(rate, 10))
	}
	values[appConfigStarsGiftsEnabledKey] = json.RawMessage(strconv.FormatBool(enabled))
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(values); err != nil {
		return cfg
	}
	signature := strconv.FormatBool(enabled) + ";" + strconv.FormatInt(rate, 10)
	hash := int((int64(cfg.Hash) + 8000009 + int64(crc32.ChecksumIEEE([]byte(signature))&0x3fffff)) & 0x7fffffff)
	if hash == 0 || hash == cfg.Hash {
		hash = cfg.Hash + 1
	}
	return domain.AppConfig{Client: cfg.Client, Hash: hash, JSON: bytes.TrimRight(body.Bytes(), "\n")}
}
