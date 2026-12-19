package domain

import (
	"errors"
	"testing"
)

func TestApplyGeneralForumTopicEdit(t *testing.T) {
	yes, no := true, false
	open := DefaultGeneralForumTopicState()
	next, action, err := ApplyGeneralForumTopicEdit(open, EditChannelForumTopicRequest{Hidden: &yes})
	if err != nil || !next.Hidden || !next.Closed || action.Hidden == nil || action.Closed != nil {
		t.Fatalf("hide = %+v %+v %v", next, action, err)
	}
	reopened, action, err := ApplyGeneralForumTopicEdit(next, EditChannelForumTopicRequest{Closed: &no})
	if err != nil || reopened.Hidden || reopened.Closed || action.Closed == nil || *action.Closed || action.Hidden != nil {
		t.Fatalf("reopen = %+v %+v %v", reopened, action, err)
	}
	unhidden, _, err := ApplyGeneralForumTopicEdit(next, EditChannelForumTopicRequest{Hidden: &no})
	if err != nil || unhidden.Hidden || !unhidden.Closed {
		t.Fatalf("unhide = %+v %v (stays closed)", unhidden, err)
	}
	if _, _, err := ApplyGeneralForumTopicEdit(open, EditChannelForumTopicRequest{Closed: &no}); !errors.Is(err, ErrChannelNotModified) {
		t.Fatalf("no-op = %v", err)
	}
	title := "General"
	if _, _, err := ApplyGeneralForumTopicEdit(open, EditChannelForumTopicRequest{Title: &title}); !errors.Is(err, ErrChannelNotModified) {
		t.Fatalf("same title = %v", err)
	}
	icon := int64(5)
	if _, _, err := ApplyGeneralForumTopicEdit(open, EditChannelForumTopicRequest{IconEmojiID: &icon}); !errors.Is(err, ErrChannelInvalid) {
		t.Fatalf("icon = %v", err)
	}
}
