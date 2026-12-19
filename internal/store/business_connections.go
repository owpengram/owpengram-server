package store

import (
	"context"

	"telesrv/internal/domain"
)

// BusinessConnectionStore keeps the Bot API side of connected business bots
// (wave4-business): the connection ids, the business messages the bot saw or
// sent, and the stories it posted. The memory and postgres PasswordStores
// implement it next to the connected-bot settings.
type BusinessConnectionStore interface {
	// UpsertBusinessBotConnection creates or updates the (owner, bot)
	// connection. An existing row keeps its id and first date.
	UpsertBusinessBotConnection(ctx context.Context, conn domain.BusinessBotConnection) (domain.BusinessBotConnection, error)
	// DisableBusinessBotConnections disables the owner's enabled connections
	// except the one with exceptBotUserID and returns the ones it changed.
	DisableBusinessBotConnections(ctx context.Context, ownerUserID, exceptBotUserID int64, date int) ([]domain.BusinessBotConnection, error)
	GetBusinessBotConnection(ctx context.Context, connectionID string) (domain.BusinessBotConnection, bool, error)
	GetBusinessBotConnectionByPair(ctx context.Context, ownerUserID, botUserID int64) (domain.BusinessBotConnection, bool, error)

	RecordBusinessBotMessages(ctx context.Context, messages []domain.BusinessBotMessage) error
	ListBusinessBotMessages(ctx context.Context, ownerUserID int64, ids []int) ([]domain.BusinessBotMessage, error)
	DeleteBusinessBotMessages(ctx context.Context, ownerUserID int64, ids []int) error

	RecordBusinessBotStory(ctx context.Context, story domain.BusinessBotStory) error
	GetBusinessBotStory(ctx context.Context, ownerUserID int64, storyID int) (domain.BusinessBotStory, bool, error)
	DeleteBusinessBotStory(ctx context.Context, ownerUserID int64, storyID int) error
}
