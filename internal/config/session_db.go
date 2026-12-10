package config

import (
	"onon/internal/paths"
	"onon/internal/session"
)

type DocumentSession = session.DocumentSession
type DocumentMark = session.DocumentMark
type RecentFileEntry = session.RecentFileEntry
type WindowTabs = session.WindowTabs
type JumpEntry = session.JumpEntry

func SessionDatabasePath() string {
	return paths.SessionDatabasePath()
}

func GetDocumentSession(path string) (DocumentSession, bool) {
	return session.Default.GetDocumentSession(AbsoluteDocumentPath(path))
}

func SetDocumentSession(path string, s DocumentSession) error {
	return session.Default.SetDocumentSession(AbsoluteDocumentPath(path), s)
}

func SetDocumentSessionAsync(path string, s DocumentSession) {
	session.Default.SetDocumentSessionAsync(AbsoluteDocumentPath(path), s)
}

func RecordRecentFile(path string, maxEntries int) error {
	return session.Default.RecordRecentFile(AbsoluteDocumentPath(path), maxEntries)
}

func RecordRecentFileAsync(path string, maxEntries int) {
	session.Default.RecordRecentFileAsync(AbsoluteDocumentPath(path), maxEntries)
}

func RecentFilesWithSessions(maxEntries int) []RecentFileEntry {
	return session.Default.RecentFilesWithSessions(maxEntries)
}

func SetLastWindowTabs(w WindowTabs) error {
	return session.Default.SetLastWindowTabs(w)
}

func LastWindowTabs() (WindowTabs, bool) {
	return session.Default.LastWindowTabs()
}

func SetJumpList(entries []JumpEntry) error {
	return session.Default.SetJumpList(entries)
}

func SetJumpListAsync(entries []JumpEntry) {
	session.Default.SetJumpListAsync(entries)
}

func JumpList() []JumpEntry {
	return session.Default.JumpList()
}

func RecentFiles(limit int) []string {
	return session.Default.RecentFiles(limit)
}

func AddPromptHistory(kind, entry string, limit int) error {
	return session.Default.AddPromptHistory(kind, entry, limit)
}

func AddPromptHistoryAsync(kind, entry string, limit int) {
	session.Default.AddPromptHistoryAsync(kind, entry, limit)
}

func PromptHistory(kind string, limit int) []string {
	return session.Default.PromptHistory(kind, limit)
}

func SetDocumentMark(path string, name string, mark DocumentMark) error {
	return session.Default.SetDocumentMark(AbsoluteDocumentPath(path), name, mark)
}

func GetDocumentMark(path string, name string) (DocumentMark, bool) {
	return session.Default.GetDocumentMark(AbsoluteDocumentPath(path), name)
}

func getSetting(name string) (string, error) {
	return session.Default.GetSetting(name)
}

func setSetting(name, value string) error {
	return session.Default.SetSetting(name, value)
}

func storedKeyBindings() (map[string]string, error) {
	return session.Default.StoredKeyBindings()
}

func storeKeyBindings(changes map[string]string) error {
	return session.Default.StoreKeyBindings(changes)
}

func deleteStoredKeyBindings(keys []string) error {
	return session.Default.DeleteStoredKeyBindings(keys)
}

func CloseSessionDatabase() {
	session.Default.Close()
}
