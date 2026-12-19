package rpc

import (
	"context"
	"strings"

	"github.com/owpengram/owpengram-td/tg"

	ioscompat "telesrv/internal/compat/ios"
	"telesrv/internal/compat/tdesktop"
	"telesrv/internal/domain"
)

// onAccountGetThemes 返回内置默认主题(emoji 预览条用)+ 当前用户「创建 ∪ 安装」的
// 自定义云主题(跨设备同步:换设备登录同账号即可看到自建主题)。哈希按整体主题集合计算,
// 集合变化即驱动客户端重取。
//
// The default emoji themes go to every format, as on Telegram:
//   - Android (format "android") builds the Chat Settings "Color theme" strip
//     from the is_default themes, rendered from settings alone (DrKLO
//     Theme.loadRemoteThemes / MediaDataController.generateEmojiPreviewThemes).
//   - iOS ("ios") and Web K ("macos") build their colour-theme carousels from
//     the themes that carry an emoticon.
//   - TDesktop ("tdesktop") shows the list as the Chat Settings "Custom
//     themes" block (Window::Theme::CloudList). A theme without a document
//     but with an emoticon and settings is a chat theme there: it is drawn
//     from its settings and applied with ApplyChatTheme, no .tdesktop-theme
//     file needed. With no themes at all the block is hidden, which is what a
//     fresh account on this server used to get.
func (r *Router) onAccountGetThemes(ctx context.Context, req *tg.AccountGetThemesRequest) (tg.AccountThemesClass, error) {
	themes := tdesktop.DefaultThemeList()
	if r.deps.Themes != nil {
		if userID, _, err := r.currentUserID(ctx); err == nil && userID != 0 {
			if userThemes, err := r.deps.Themes.ListForUser(ctx, userID); err == nil {
				for _, t := range userThemes {
					themes = append(themes, *r.tgTheme(ctx, t, userID))
				}
			}
		}
	}
	if ClientTypeFrom(ctx) == ClientTypeIOS {
		themes = ioscompat.ProjectThemes(themes)
	}
	hash, err := themesListHash(themes)
	if err != nil {
		return nil, internalErr()
	}
	if req != nil && req.GetHash() == hash {
		return &tg.AccountThemesNotModified{}, nil
	}
	return &tg.AccountThemes{Hash: hash, Themes: themes}, nil
}

// onAccountGetChatThemes applies the same iOS ARGB projection as account.getThemes.
// The projected content hash is intentionally distinct from the historical
// Android/TDesktop catalog hash, forcing clients with the transparent-color
// response cached to fetch the corrected payload once.
func (r *Router) onAccountGetChatThemes(ctx context.Context, hash int64) (tg.AccountThemesClass, error) {
	if _, _, err := r.currentUserID(ctx); err != nil {
		return nil, internalErr()
	}
	if ClientTypeFrom(ctx) != ClientTypeIOS {
		return tdesktop.ChatThemes(hash), nil
	}
	base, ok := tdesktop.ChatThemes(0).(*tg.AccountThemes)
	if !ok {
		return nil, internalErr()
	}
	themes := ioscompat.ProjectThemes(base.Themes)
	projectedHash, err := themesListHash(themes)
	if err != nil {
		return nil, internalErr()
	}
	if hash == projectedHash {
		return &tg.AccountThemesNotModified{}, nil
	}
	return &tg.AccountThemes{Hash: projectedHash, Themes: themes}, nil
}

// onAccountUploadTheme 把客户端上传的 .attheme 文件落成可下载的 Document 并返回。
// 它不创建主题实体——客户端随后用返回的 Document 调 createTheme/updateTheme。
func (r *Router) onAccountUploadTheme(ctx context.Context, req *tg.AccountUploadThemeRequest) (tg.DocumentClass, error) {
	if req == nil {
		return nil, tgerr400("THEME_FILE_INVALID")
	}
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	if userID == 0 {
		return nil, authKeyUnregisteredErr()
	}
	if r.deps.Files == nil {
		return nil, notImplementedErr()
	}
	if req.File == nil {
		return nil, tgerr400("THEME_FILE_INVALID")
	}
	if !strings.HasPrefix(req.MimeType, "application/x-tgtheme-") {
		return nil, tgerr400("THEME_MIME_INVALID")
	}
	ref, ok := uploadedFileRef(userID, req.File)
	if !ok {
		return nil, tgerr400("THEME_FILE_INVALID")
	}
	spec := domain.DocumentSpec{
		MimeType:   req.MimeType,
		Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrFilename, FileName: req.FileName}},
	}
	if thumb, ok := req.GetThumb(); ok {
		if tref, ok2 := uploadedFileRef(userID, thumb); ok2 {
			spec.Thumb = &tref
		}
	}
	doc, err := r.deps.Files.CreateDocumentFromUpload(ctx, ref, spec)
	if err != nil {
		return nil, mediaUploadErr(err)
	}
	return tgDocument(doc), nil
}

// onAccountCreateTheme 创建一份新的自定义云主题。空 slug 由服务端自动分配;返回的
// tg.Theme 设 creator=true,使客户端下次重传走 updateTheme 而非再次 create。
func (r *Router) onAccountCreateTheme(ctx context.Context, req *tg.AccountCreateThemeRequest) (*tg.Theme, error) {
	if req == nil {
		return nil, themeInvalidErr()
	}
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	if userID == 0 {
		return nil, authKeyUnregisteredErr()
	}
	if r.deps.Themes == nil {
		return nil, notImplementedErr()
	}
	spec := domain.ThemeSpec{
		CreatorUserID: userID,
		Slug:          req.Slug,
		Title:         req.Title,
	}
	if doc, ok := req.GetDocument(); ok {
		if d, ok2 := doc.(*tg.InputDocument); ok2 {
			spec.DocumentID = d.ID
		}
	}
	if settings, ok := req.GetSettings(); ok {
		spec.Settings = domainThemeSettingsFromInput(settings)
	}
	t, err := r.deps.Themes.Create(ctx, spec)
	if err != nil {
		return nil, themeErr(err)
	}
	r.invalidateRPCProjectionForUser(userID)
	return projectThemeForClient(ctx, r.tgTheme(ctx, t, userID)), nil
}

// onAccountUpdateTheme 更新创建者自己的主题(部分字段)。
func (r *Router) onAccountUpdateTheme(ctx context.Context, req *tg.AccountUpdateThemeRequest) (*tg.Theme, error) {
	if req == nil {
		return nil, themeInvalidErr()
	}
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	if userID == 0 {
		return nil, authKeyUnregisteredErr()
	}
	if r.deps.Themes == nil {
		return nil, notImplementedErr()
	}
	ref, ok := themeRefFromInput(req.Theme)
	if !ok {
		return nil, themeInvalidErr()
	}
	var upd domain.ThemeUpdate
	if v, ok := req.GetSlug(); ok {
		upd.Slug = &v
	}
	if v, ok := req.GetTitle(); ok {
		upd.Title = &v
	}
	if doc, ok := req.GetDocument(); ok {
		if d, ok2 := doc.(*tg.InputDocument); ok2 {
			id := d.ID
			upd.DocumentID = &id
		}
	}
	if settings, ok := req.GetSettings(); ok {
		s := domainThemeSettingsFromInput(settings)
		upd.Settings = &s
	}
	t, err := r.deps.Themes.Update(ctx, userID, ref, upd)
	if err != nil {
		return nil, themeErr(err)
	}
	r.invalidateRPCProjectionForUser(userID)
	return projectThemeForClient(ctx, r.tgTheme(ctx, t, userID)), nil
}

// onAccountSaveTheme 把主题加入/移出用户的已存列表。
func (r *Router) onAccountSaveTheme(ctx context.Context, req *tg.AccountSaveThemeRequest) (bool, error) {
	if req == nil {
		return false, themeInvalidErr()
	}
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return false, internalErr()
	}
	if userID == 0 {
		return false, authKeyUnregisteredErr()
	}
	if _, ok := tdesktop.LookupDefaultTheme(req.Theme); ok {
		// Default catalog themes are always present in account.getThemes. Saving
		// or unsaving one is therefore an idempotent signal and must not create a
		// synthetic custom-theme row or user install.
		return true, nil
	}
	if r.deps.Themes == nil {
		return false, notImplementedErr()
	}
	ref, ok := themeRefFromInput(req.Theme)
	if !ok {
		return false, themeInvalidErr()
	}
	if req.Unsave {
		err = r.deps.Themes.Unsave(ctx, userID, ref)
	} else {
		err = r.deps.Themes.Save(ctx, userID, ref)
	}
	if err != nil {
		return false, themeErr(err)
	}
	r.invalidateRPCProjectionForUser(userID)
	return true, nil
}

// onAccountInstallTheme 应用主题(计数 +1,加入已安装列表)。无 theme 引用时为
// 「安装本地/基础主题」的 no-op。
func (r *Router) onAccountInstallTheme(ctx context.Context, req *tg.AccountInstallThemeRequest) (bool, error) {
	if req == nil {
		return false, themeInvalidErr()
	}
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return false, internalErr()
	}
	if userID == 0 {
		return false, authKeyUnregisteredErr()
	}
	dark := req.GetDark()
	theme, ok := req.GetTheme()
	if !ok {
		return true, nil // 无 theme 引用:基础主题 no-op 安装
	}
	if _, ok := tdesktop.LookupDefaultTheme(theme); ok {
		// The immutable defaults were issued by account.getThemes but do not
		// live in the custom theme store. Applying one is a successful signal;
		// the Android client owns the active day/night choice locally.
		return true, nil
	}
	if r.deps.Themes == nil {
		return false, notImplementedErr()
	}
	ref, ok := themeRefFromInput(theme)
	if !ok {
		return false, themeInvalidErr()
	}
	if err := r.deps.Themes.Install(ctx, userID, ref, dark); err != nil {
		return false, themeErr(err)
	}
	r.invalidateRPCProjectionForUser(userID)
	return true, nil
}

// onAccountGetTheme 按 id 或 slug(公开 addtheme 深链)取主题。
func (r *Router) onAccountGetTheme(ctx context.Context, req *tg.AccountGetThemeRequest) (*tg.Theme, error) {
	if req == nil {
		return nil, themeInvalidErr()
	}
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	if t, ok := tdesktop.LookupDefaultTheme(req.Theme); ok {
		return projectThemeForClient(ctx, &t), nil
	}
	if r.deps.Themes == nil {
		return nil, notImplementedErr()
	}
	ref, ok := themeRefFromInput(req.Theme)
	if !ok {
		return nil, themeInvalidErr()
	}
	t, ok, err := r.deps.Themes.Get(ctx, ref)
	if err != nil {
		return nil, themeErr(err)
	}
	if !ok {
		return nil, themeInvalidErr()
	}
	return projectThemeForClient(ctx, r.tgTheme(ctx, t, userID)), nil
}

func projectThemeForClient(ctx context.Context, theme *tg.Theme) *tg.Theme {
	if theme == nil || ClientTypeFrom(ctx) != ClientTypeIOS {
		return theme
	}
	projected := ioscompat.ProjectThemes([]tg.Theme{*theme})
	if len(projected) == 0 {
		return theme
	}
	return &projected[0]
}
