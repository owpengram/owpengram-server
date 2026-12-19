package help

import (
	"fmt"

	"telesrv/internal/domain"
)

// suggested-money: the app config keys the official clients read for paid
// suggested posts (tdesktop main_app_config.cpp, Android AppGlobalConfig.java,
// iOS/Web the same names), filled from the rules the server enforces. The
// values equal Telegram's defaults. ton_suggested_post_* are not sent: this
// server has no TON, an approval of a TON price ends in balance_too_low.
var suggestedPostAppConfig = fmt.Sprintf(
	`,"stars_suggested_post_amount_min":%d,"stars_suggested_post_amount_max":%d,"stars_suggested_post_commission_permille":%d,"stars_suggested_post_age_min":%d,"stars_suggested_post_future_min":%d,"stars_suggested_post_future_max":%d`,
	domain.SuggestedPostMinStars, domain.SuggestedPostMaxStars, domain.SuggestedPostCommissionPermille,
	domain.SuggestedPostAgeMin, domain.SuggestedPostFutureMin, domain.SuggestedPostFutureMax)
