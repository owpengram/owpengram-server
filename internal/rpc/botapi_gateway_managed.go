package rpc

import (
	"context"
	"errors"

	"telesrv/internal/domain"
)

// wave5-managed: the Bot API side of managed bots. Only the manager bot of a
// managed bot may read or replace its token and change its access settings.

func botAPIManagedBotErr(err error) error {
	switch {
	case errors.Is(err, domain.ErrBotNotManaged), errors.Is(err, domain.ErrBotNotFound):
		return errors.New("BOTAPI_NOT_MANAGED_BOT")
	case errors.Is(err, domain.ErrManagedBotAccessUsersTooMany):
		return errors.New("BOTAPI_ADDED_USER_IDS_INVALID")
	default:
		return err
	}
}

// BotAPIManagedBotToken implements getManagedBotToken (replace=false) and
// replaceManagedBotToken (replace=true).
func (r *Router) BotAPIManagedBotToken(ctx context.Context, botID, userID int64, replace bool) (string, error) {
	managed, ok := r.managedBots()
	if !ok || botID == 0 {
		return "", errors.New("BOTAPI_NOT_MANAGED_BOT")
	}
	token, err := managed.ManagedBotToken(ctx, botID, userID, replace)
	if err != nil {
		if errors.Is(err, domain.ErrBotSessionsNotRevoked) && token != "" {
			return token, nil
		}
		return "", botAPIManagedBotErr(err)
	}
	return token, nil
}

// BotAPIManagedBotAccessSettings implements getManagedBotAccessSettings.
func (r *Router) BotAPIManagedBotAccessSettings(ctx context.Context, botID, userID int64) (domain.BotAPIManagedBotAccessSettings, error) {
	managed, ok := r.managedBots()
	if !ok || botID == 0 {
		return domain.BotAPIManagedBotAccessSettings{}, errors.New("BOTAPI_NOT_MANAGED_BOT")
	}
	settings, err := managed.ManagedBotAccess(ctx, botID, userID)
	if err != nil {
		return domain.BotAPIManagedBotAccessSettings{}, botAPIManagedBotErr(err)
	}
	out := domain.BotAPIManagedBotAccessSettings{Restricted: settings.AccessRestricted}
	if settings.AccessRestricted && len(settings.AccessUserIDs) > 0 {
		byID := make(map[int64]domain.User)
		for _, u := range r.domainUsersForIDs(ctx, botID, settings.AccessUserIDs) {
			byID[u.ID] = u
		}
		for _, id := range settings.AccessUserIDs {
			u, found := byID[id]
			if !found {
				u = domain.User{ID: id}
			}
			out.Users = append(out.Users, u)
		}
	}
	return out, nil
}

// BotAPISetManagedBotAccessSettings implements setManagedBotAccessSettings.
// Every added user must exist.
func (r *Router) BotAPISetManagedBotAccessSettings(ctx context.Context, botID, userID int64, restricted bool, addedUserIDs []int64) (bool, error) {
	managed, ok := r.managedBots()
	if !ok || botID == 0 {
		return false, errors.New("BOTAPI_NOT_MANAGED_BOT")
	}
	if restricted && len(addedUserIDs) > 0 && r.deps.Users != nil {
		for _, id := range addedUserIDs {
			if _, found, err := r.deps.Users.ByID(ctx, botID, id); err != nil {
				return false, err
			} else if !found {
				return false, errors.New("USER_ID_INVALID")
			}
		}
	}
	if !restricted {
		addedUserIDs = nil
	}
	if err := managed.SetManagedBotAccess(ctx, botID, userID, restricted, addedUserIDs); err != nil {
		return false, botAPIManagedBotErr(err)
	}
	r.invalidateRPCProjectionForUser(userID)
	return true, nil
}
