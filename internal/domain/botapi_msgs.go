package domain

// Inputs of the Bot API message methods added in wave 2 (msgs area):
// copyMessage(s), sendMediaGroup, sendPoll, editMessageMedia and
// editMessageLiveLocation.

// BotAPICopyOptions are the copyMessage / copyMessages parameters that change
// the copied content.
type BotAPICopyOptions struct {
	// RemoveCaption drops the caption of copied media (copyMessages).
	RemoveCaption bool
	// SetCaption replaces the caption of copied media with Caption/Entities
	// (copyMessage caption, caption_entities, parse_mode).
	SetCaption bool
	Caption    string
	Entities   []MessageEntity
	// SetInvertMedia sets show_caption_above_media to InvertMedia.
	SetInvertMedia bool
	InvertMedia    bool
	// VideoStartTimestamp is copyMessage video_start_timestamp (0 keeps it).
	VideoStartTimestamp int
}

// BotAPIMediaGroupItem is one InputMedia of sendMediaGroup.
type BotAPIMediaGroupItem struct {
	Kind        string // photo, video, document, audio
	File        BotAPIFileInput
	Caption     string
	Entities    []MessageEntity
	Spoiler     bool
	InvertMedia bool
}

// BotAPIPollInput is the content of a Bot API sendPoll.
type BotAPIPollInput struct {
	Question         string
	QuestionEntities []MessageEntity
	Options          []BotAPIPollOption
	// Anonymous is is_anonymous (Telegram's default is true).
	Anonymous      bool
	Quiz           bool
	MultipleAnswer bool
	// CorrectOptionIDs are the 0-based correct options of a quiz.
	CorrectOptionIDs    []int
	Explanation         string
	ExplanationEntities []MessageEntity
	OpenPeriod          int
	CloseDate           int
	Closed              bool
	// Description is the poll description, sent as the message text.
	Description         string
	DescriptionEntities []MessageEntity
}

// BotAPIPollOption is one InputPollOption.
type BotAPIPollOption struct {
	Text     string
	Entities []MessageEntity
}

// BotAPIEditMediaInput is the new media of editMessageMedia.
type BotAPIEditMediaInput struct {
	Kind          string // animation, audio, document, photo, video, live_photo
	File          BotAPIFileInput
	SecondaryFile BotAPIFileInput
	Caption       string
	Entities      []MessageEntity
	Spoiler       bool
	InvertMedia   bool
}

// BotAPILiveLocationEdit is editMessageLiveLocation (Stop=false) or
// stopMessageLiveLocation (Stop=true).
type BotAPILiveLocationEdit struct {
	Stop               bool
	Latitude           float64
	Longitude          float64
	HorizontalAccuracy int
	// LivePeriod is the new live_period; 0 keeps the current one.
	LivePeriod           int
	Heading              int
	ProximityAlertRadius int
}
