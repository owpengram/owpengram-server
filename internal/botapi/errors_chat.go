package botapi

// Error texts of the chat methods (wave2-chat). Registered from this file so
// the shared tables in errors.go stay untouched by the parallel work; the
// texts are Telegram's (Client.cpp and TDLib's DialogParticipantManager /
// ChatManager answers).

var apiChatErrorTexts = map[string]apiErrorText{
	"BOTAPI_PRIVATE_MEMBER_STATUS":          {0, "chat member status can't be changed in private chats"},
	"BOTAPI_ONLY_SUPERGROUP_CHANNEL":        {0, "method is available only in supergroup and channel chats"},
	"BOTAPI_ONLY_SUPERGROUPS":               {0, "method is available only for supergroups"},
	"BOTAPI_NO_PRIVATE_ADMINS":              {0, "there are no administrators in the private chat"},
	"BOTAPI_MEMBER_LIST_INACCESSIBLE":       {0, "member list is inaccessible"},
	"BOTAPI_PRIVATE_TITLE":                  {0, "can't change private chat title"},
	"BOTAPI_PRIVATE_DESCRIPTION":            {0, "can't change private chat description"},
	"BOTAPI_PRIVATE_PHOTO":                  {0, "can't change private chat photo"},
	"BOTAPI_PRIVATE_PERMISSIONS":            {0, "can't change private chat permissions"},
	"BOTAPI_PRIVATE_INVITE":                 {0, "can't invite members to a private chat"},
	"BOTAPI_PRIVATE_JOIN_REQUESTS":          {0, "can't process join requests in private chats"},
	"BOTAPI_CANT_RESTRICT_SELF":             {0, "can't restrict self"},
	"BOTAPI_CANT_PROMOTE_SELF":              {0, "can't promote self"},
	"BOTAPI_CANT_REMOVE_OWNER":              {0, "can't remove chat owner"},
	"BOTAPI_OWNER_CUSTOM_TITLE":             {0, "only the owner can edit their custom title"},
	"BOTAPI_NOT_ADMINISTRATOR":              {0, "user is not an administrator"},
	"BOTAPI_CUSTOM_TITLE_RIGHTS":            {0, "not enough rights to change custom title of the user"},
	"BOTAPI_SENDER_CHAT_BAN_UNSUPPORTED":    {0, "banning of sender chats is not supported by this server"},
	"BOTAPI_SENDER_CHAT_ID_INVALID":         {0, "invalid sender_chat_id specified"},
	"BOTAPI_SUBSCRIPTION_LINKS_UNSUPPORTED": {0, "subscription invite links are not supported by this server"},
	"BOTAPI_PERMISSIONS_REQUIRED":           {0, "parameter \"permissions\" is required"},
	"BOTAPI_PERMISSIONS_INVALID":            {0, "can't parse ChatPermissions JSON object"},
	"BOTAPI_NO_PHOTO":                       {0, "there is no photo in the request"},
	"BOTAPI_PHOTO_NOT_UPLOADED":             {0, "photo must be uploaded as an InputFile"},
	"BOTAPI_INVITE_NAME_TOO_LONG":           {0, "invite link name is too long"},
	"BOTAPI_INVITE_LIMIT_WITH_REQUEST":      {0, "member limit can't be specified for links requiring administrator approval"},
	"CHAT_TITLE_EMPTY":                      {0, "chat title can't be empty"},
	"CHAT_ABOUT_TOO_LONG":                   {0, "chat description is too long"},
	"BUSINESS_CONNECTION_INVALID":           {0, "business connection not found"},
}

// apiChatMethodErrorTexts are the texts that depend on the method, most of
// all CHAT_ADMIN_REQUIRED, which TDLib reports per action.
var apiChatMethodErrorTexts = map[string]map[string]apiErrorText{
	"CHAT_ADMIN_REQUIRED": {
		"banchatmember":                   {0, "not enough rights to restrict/unrestrict chat member"},
		"kickchatmember":                  {0, "not enough rights to restrict/unrestrict chat member"},
		"unbanchatmember":                 {0, "not enough rights to restrict/unrestrict chat member"},
		"restrictchatmember":              {0, "not enough rights to restrict/unrestrict chat member"},
		"banchatsenderchat":               {0, "not enough rights to restrict/unrestrict chat member"},
		"unbanchatsenderchat":             {0, "not enough rights to restrict/unrestrict chat member"},
		"promotechatmember":               {0, "not enough rights"},
		"setchatadministratorcustomtitle": {0, "not enough rights to change custom title of the user"},
		"setchatpermissions":              {0, "not enough rights to change chat permissions"},
		"pinchatmessage":                  {0, "not enough rights to manage pinned messages in the chat"},
		"unpinchatmessage":                {0, "not enough rights to manage pinned messages in the chat"},
		"unpinallchatmessages":            {0, "not enough rights to manage pinned messages in the chat"},
		"setchattitle":                    {0, "not enough rights to change chat title"},
		"setchatdescription":              {0, "not enough rights to change chat description"},
		"setchatphoto":                    {0, "not enough rights to change chat photo"},
		"deletechatphoto":                 {0, "not enough rights to change chat photo"},
		"exportchatinvitelink":            {0, "not enough rights to export chat invite link"},
		"createchatinvitelink":            {0, "not enough rights to manage chat invite link"},
		"editchatinvitelink":              {0, "not enough rights to manage chat invite link"},
		"revokechatinvitelink":            {0, "not enough rights to manage chat invite link"},
		"approvechatjoinrequest":          {0, "not enough rights to manage join requests"},
		"declinechatjoinrequest":          {0, "not enough rights to manage join requests"},
	},
	"USER_CREATOR": {
		"banchatmember":      {0, "can't remove chat owner"},
		"kickchatmember":     {0, "can't remove chat owner"},
		"unbanchatmember":    {0, "can't remove chat owner"},
		"restrictchatmember": {0, "can't remove chat owner"},
		"promotechatmember":  {0, "can't demote chat creator"},
	},
	"MESSAGE_ID_INVALID": {
		"unpinchatmessage": {0, "message to unpin not found"},
	},
	"USER_NOT_FOUND": {
		"getchatmember": {0, "user not found"},
	},
}

func init() {
	for marker, entry := range apiChatErrorTexts {
		if _, exists := apiErrorTexts[marker]; !exists {
			apiErrorTexts[marker] = entry
		}
	}
	for marker, byMethod := range apiChatMethodErrorTexts {
		target, ok := apiMethodErrorTexts[marker]
		if !ok {
			target = map[string]apiErrorText{}
			apiMethodErrorTexts[marker] = target
		}
		for method, entry := range byMethod {
			if _, exists := target[method]; !exists {
				target[method] = entry
			}
		}
	}
}
