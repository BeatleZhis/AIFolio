package web

import (
	"net/http"
	"strings"

	"github.com/BeatleZhis/AIFolio/internal/domain"
)

// Lang is the language of the pages the service itself renders: the login
// page, the dashboard and the reader's own decorations. Russian is the
// default; a reader who chose English gets English whatever the account.
type Lang string

const (
	LangRU Lang = "ru"
	LangEN Lang = "en"
)

// LangCookie remembers the reader's choice; it is a preference, not a secret,
// and it is not sent to the reader host, which is a different site.
const LangCookie = "aifolio_lang"

// ParseLang maps a value to a known language; "" when it is none of them.
func ParseLang(v string) Lang {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "ru", "ru-ru", "ru-ua", "ru-kz", "ru-by":
		return LangRU
	case "en", "en-us", "en-gb", "en-au", "en-ca", "en-ie", "en-nz":
		return LangEN
	}
	if i := strings.IndexByte(v, '-'); i > 0 {
		return ParseLang(v[:i])
	}
	return ""
}

// DetectLang reads the reader's choice from the cookie; without one it
// follows the browser's Accept-Language, and falls back to Russian.
func DetectLang(r *http.Request) Lang {
	if c, err := r.Cookie(LangCookie); err == nil {
		if l := ParseLang(c.Value); l != "" {
			return l
		}
	}
	for _, part := range strings.Split(r.Header.Get("Accept-Language"), ",") {
		tag := strings.TrimSpace(strings.SplitN(part, ";", 2)[0])
		if l := ParseLang(tag); l != "" {
			return l
		}
	}
	return LangRU
}

// msg is one message in both languages.
type msg struct{ ru, en string }

// messages holds every string the service's own pages show. The tests demand
// that a key never lacks a language, so T never falls back in a release.
var messages = map[string]msg{
	// header and navigation
	"nav.logout":            {"Выйти", "Sign out"},
	"nav.version":           {"версия сборки", "build version"},
	"nav.back":              {"← Назад", "← Back"},
	"lang.aria":             {"Язык", "Language"},
	"nav.artifacts":         {"← Артефакты", "← Artifacts"},
	"nav.audit":             {"Аудит", "Audit"},
	"nav.connections":       {"Подключения", "Connections"},
	"nav.audit.title":       {"Аудит", "Audit"},
	"nav.connections.title": {"Подключения", "Connections"},
	// login page
	"login.title":            {"Вход", "Sign in"},
	"login.signed_in_as":     {"Вы вошли как %s.", "You are signed in as %s."},
	"login.to_artifacts":     {"К артефактам", "Go to artifacts"},
	"login.or_org":           {"Или через аккаунт организации:", "Or with your organization account:"},
	"login.org_only":         {"Вход в дашборд — через аккаунт организации.", "Dashboard sign-in goes through your organization account."},
	"login.sign_in_with":     {"Войти через %s", "Sign in with %s"},
	"login.with_password":    {"Войти с паролем", "Sign in with a password"},
	"login.with_ldap":        {"Войти через LDAP", "Sign in with LDAP"},
	"login.with_sso":         {"Войти через SSO (OIDC)", "Sign in with SSO (OIDC)"},
	"login.dev":              {"Локальный вход без пароля (только для разработки)", "Local sign-in without a password (development only)"},
	"login.disabled.title":   {"Вход в дашборд выключен: способ входа не настроен.", "Dashboard sign-in is off: no sign-in method is configured."},
	"login.disabled.agents":  {"Агентам дашборд не нужен: они публикуют документы через MCP с личным токеном. Токен создаёт администратор одной командой", "Agents do not need the dashboard: they publish documents through MCP with a personal token. An administrator creates the token with one command:"},
	"login.disabled.welcome": {"— аккаунт заведётся сам, и ему опубликуется документ «Знакомство с AIFolio». Вход в дашборд включается одним из способов: встроенный пароль (", "— the account is created on the spot and receives the document \"Meet AIFolio\". Dashboard sign-in is enabled by one of: the built-in password ("},
	"login.disabled.rest":    {"), пароль задаёт ", "), the password is set with "},
	"login.disabled.tail":    {"), OIDC или LDAP.", "), OIDC or LDAP."},
	"login.csrf_stale":       {"Форма устарела. Откройте страницу входа заново.", "The form has expired. Open the sign-in page again."},
	"login.rate_limited":     {"Слишком много попыток входа. Подождите и попробуйте снова.", "Too many sign-in attempts. Wait and try again."},
	"login.bad_creds":        {"Неверный логин или пароль.", "Wrong user name or password."},
	"login.bad_creds_pw":     {"Неверный email или пароль. Пять неудач подряд блокируют аккаунт на 15 минут.", "Wrong email or password. Five failures in a row lock the account for 15 minutes."},
	"login.begin_failed":     {"не удалось начать вход через %s", "could not start sign-in with %s"},
	"login.finish_failed":    {"вход не удался: %v", "sign-in failed: %v"},
	"login.dev_user_name":    {"Локальный разработчик", "Local developer"},
	// login form fields (the providers draw the same form in both languages)
	"form.password": {"Пароль", "Password"},
	"form.username": {"Имя пользователя", "Username"},
	"form.submit":   {"Войти", "Sign in"},
	// errors
	"err.title":     {"Ошибка", "Error"},
	"err.generic":   {"Запрос не удалось выполнить. Попробуйте позже.", "The request could not be completed. Try again later."},
	"err.denied":    {"Отказано", "Denied"},
	"err.not_found": {"Не найдено", "Not found"},
	"err.retry":     {". Обновите страницу и повторите.", ". Reload the page and try again."},
	// artifact list
	"list.title":         {"Мои артефакты", "My artifacts"},
	"list.q.label":       {"Поиск по названию", "Search by title"},
	"list.q.placeholder": {"часть названия", "part of the title"},
	"list.state":         {"Состояние", "State"},
	"list.state.active":  {"Активные", "Active"},
	"list.state.closed":  {"Закрытые", "Closed"},
	"list.state.all":     {"Все", "All"},
	"list.format":        {"Формат", "Format"},
	"list.any_m":         {"Любой", "Any"},
	"list.any_f":         {"Любая", "Any"},
	"list.published":     {"Публикация", "Publication"},
	"list.pub.yes":       {"Опубликован", "Published"},
	"list.pub.no":        {"Не опубликован", "Not published"},
	"list.sort":          {"Сортировка", "Sort"},
	"list.sort.updated":  {"По времени", "By time"},
	"list.sort.title":    {"По названию", "By title"},
	"list.dir":           {"Порядок", "Order"},
	"list.dir.desc":      {"По убыванию", "Descending"},
	"list.dir.asc":       {"По возрастанию", "Ascending"},
	"list.show":          {"Показать", "Show"},
	"list.reset":         {"Сбросить", "Reset"},
	"list.found":         {"Найдено:", "Found:"},
	"list.first":         {", показаны первые", ", showing the first"},
	"list.closed_count":  {"Закрытых:", "Closed:"},
	"th.title":           {"Заголовок", "Title"},
	"th.format":          {"Формат", "Format"},
	"th.build":           {"Сборка", "Build"},
	"th.updated":         {"Обновлён", "Updated"},
	"list.open":          {"Открыть", "Open"},
	"list.closed_badge":  {"закрыта", "closed"},
	"list.no_closed":     {"Закрытых артефактов нет.", "No closed artifacts."},
	"list.no_match":      {"Ничего не найдено по выбранным условиям.", "Nothing matches the selected filters."},
	"list.no_active":     {"Активных артефактов нет. Закрытых:", "No active artifacts. Closed:"},
	"list.show_closed":   {"показать закрытые", "show closed"},
	"list.empty":         {"Пока пусто. Опубликуйте первый документ через MCP-инструмент", "Nothing yet. Publish the first document with the MCP tool"},
	"list.publish_hint":  {"Публикация:", "Publishing:"},
	"list.with_header":   {"с заголовком", "with the header"},
	"list.tokens_on":     {"Токены — на вкладке", "Tokens are on the"},
	"list.audit_hint":    {"журнал действий —", "the action log:"},
	// artifact page
	"art.open":           {"Открыть", "Open"},
	"art.restore":        {"Восстановить", "Restore"},
	"art.delete":         {"Удалить", "Delete"},
	"art.delete.confirm": {"Закрыть публичную ссылку? Через %d дней документ будет удалён безвозвратно.", "Close the public link? After %d days the document will be deleted for good."},
	"art.published":      {"опубликовано", "published"},
	"art.link_closed":    {"ссылка закрыта", "link closed"},
	"art.unpublished":    {"не опубликовано", "not published"},
	"art.version":        {"версия", "version"},
	"art.link_hint":      {"Публичная ссылка — клик по полю выделяет её целиком.", "Public link: click the field to select it whole."},
	"art.link_aria":      {"Публичная ссылка", "Public link"},
	"art.copy":           {"Копировать", "Copy"},
	"art.copied":         {"Скопировано", "Copied"},
	"art.closed_hint":    {"Ссылка закрыта. Восстановление возможно в течение %d дней.", "The link is closed. You can restore it within %d days."},
	"art.link_pending":   {"Публичная ссылка появится после успешной сборки.", "The public link appears after a successful build."},
	"art.revisions":      {"Ревизии", "Revisions"},
	"th.status":          {"Статус", "Status"},
	"th.created":         {"Создана", "Created"},
	"th.reason":          {"Причина", "Reason"},
	"art.rollback":       {"Откатить", "Roll back"},
	"art.no_revisions":   {"Ревизий нет.", "No revisions."},
	// connections
	"conn.new":         {"Новое подключение", "New connection"},
	"conn.hint":        {"Токен показывается один раз. Агент передаёт его в заголовке", "The token is shown once. An agent sends it in the header"},
	"conn.hint2":       {"; доступа к дашборду токен не даёт.", "; it does not give access to the dashboard."},
	"conn.label":       {"Название", "Name"},
	"conn.ttl":         {"Срок действия", "Lifetime"},
	"conn.ttl.90":      {"90 дней", "90 days"},
	"conn.ttl.30":      {"30 дней", "30 days"},
	"conn.ttl.180":     {"180 дней", "180 days"},
	"conn.ttl.365":     {"365 дней", "365 days"},
	"conn.create":      {"Создать токен", "Create token"},
	"th.name":          {"Название", "Name"},
	"th.type":          {"Тип", "Type"},
	"th.expires":       {"Истекает", "Expires"},
	"th.last_used":     {"Последнее использование", "Last used"},
	"conn.kind.pat":    {"токен", "token"},
	"conn.kind.system": {"системное", "system"},
	"conn.system":      {"Системное подключение", "System connection"},
	"conn.revoke":      {"Отозвать", "Revoke"},
	"conn.none":        {"Подключений нет.", "No connections."},
	// token created
	"created.title": {"Токен создан", "Token created"},
	"created.copy":  {"Скопируйте токен сейчас — повторно он не показывается:", "Copy the token now: it is not shown again."},
	"created.conn":  {"Подключение «%s», действует до %s.", "Connection \"%s\", valid until %s."},
	"created.mcp":   {"Для MCP-клиента: URL", "For an MCP client: URL"},
	"created.mcp2":  {", заголовок", ", the header"},
	"created.mcp3":  {" с этим токеном.", " with this token."},
	"created.done":  {"Готово", "Done"},
	// audit
	"audit.action":           {"Действие", "Action"},
	"audit.all":              {"Все", "All"},
	"audit.intro":            {"Вход, удаление, восстановление, откат и токены записываются автоматически; чтение не записывается. Записи хранятся %d дней.", "Sign-ins, deletions, restores, rollbacks and tokens are logged automatically; reading is not logged. Entries are kept for %d days."},
	"audit.th.time":          {"Время", "Time"},
	"audit.th.object":        {"Объект", "Object"},
	"audit.th.via":           {"Откуда", "Via"},
	"audit.th.detail":        {"Детали", "Details"},
	"audit.no_match":         {"Ничего не найдено по выбранному условию.", "Nothing matches the selected filter."},
	"audit.empty":            {"Записей пока нет.", "No entries yet."},
	"audit.act.login":        {"Вход", "Sign-in"},
	"audit.act.close":        {"Удаление", "Deletion"},
	"audit.act.restore":      {"Восстановление", "Restore"},
	"audit.act.rollback":     {"Откат ревизии", "Revision rollback"},
	"audit.act.token_create": {"Выпуск токена", "Token created"},
	"audit.act.token_revoke": {"Отзыв токена", "Token revoked"},
	"via.pat":                {"токен", "token"},
	"via.oauth":              {"OAuth", "OAuth"},
	"via.session":            {"дашборд", "dashboard"},
	"via.cli":                {"CLI", "CLI"},
	"via.password":           {"пароль", "password"},
	"via.ldap":               {"LDAP", "LDAP"},
	"via.oidc":               {"SSO", "SSO"},
	"via.dev":                {"dev-вход", "dev sign-in"},
	// reader decorations
	"reader.theme.title": {"Включить тёмную тему", "Switch to the dark theme"},
	"reader.theme.aria":  {"Переключить тему", "Toggle theme"},
	"reader.theme.dark":  {"Включить светлую тему", "Switch to the light theme"},
	"reader.theme.light": {"Включить тёмную тему", "Switch to the dark theme"},
}

// T returns the message in the language. An unknown key shows as the key
// itself: the tests forbid it, so it can only mean a broken build.
func (l Lang) T(key string) string {
	m, ok := messages[key]
	if !ok {
		return key
	}
	if l == LangEN {
		return m.en
	}
	return m.ru
}

// auditLabel names an audit action; an action outside the dictionary shows
// as its code.
func auditLabel(l Lang, action domain.AuditAction) string {
	if s := l.T("audit.act." + string(action)); s != "" && !strings.HasPrefix(s, "audit.act.") {
		return s
	}
	return string(action)
}

// viaLabel names how a request was established; an unknown way shows as is.
func viaLabel(l Lang, via string) string {
	if s := l.T("via." + via); s != "" && !strings.HasPrefix(s, "via.") {
		return s
	}
	return via
}

// switchLabel names a form provider's switch link.
func switchLabel(l Lang, provider string) string {
	switch provider {
	case "ldap":
		return l.T("login.with_ldap")
	case "password":
		return l.T("login.with_password")
	case "oidc":
		return l.T("login.with_sso")
	}
	return strings.ReplaceAll(l.T("login.sign_in_with"), "%s", provider)
}

// label of a provider in the "Sign in with" buttons.
func providerLabel(l Lang, provider string) string {
	switch provider {
	case "ldap":
		return "LDAP"
	case "oidc":
		return "SSO (OIDC)"
	}
	return provider
}
