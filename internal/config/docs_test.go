package config

import (
	"encoding/json"
	"fmt"
	"go/ast"
	goparser "go/parser"
	"go/token"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/docsref"
)

// descriptions is the one thing the generator cannot read from the code: what
// each setting means. Every setting read in config.go must have a line here,
// and a line without a setting fails too. descriptionsEn is the English page's
// copy of the same table under the same rule: a new setting gets a line in
// both tables.
var descriptions = map[string]string{
	"AUTH_ADMIN_EMAILS":             "Адреса администраторов (через запятую); дополняют роли из групп IdP.",
	"AUTH_BOOTSTRAP_ADMIN_EMAIL":    "Email первого администратора, создаваемого при старте; задаётся вместе с паролем.",
	"AUTH_BOOTSTRAP_ADMIN_PASSWORD": "Пароль первого администратора (в чарте — из Secret); в values его не пишут.",
	"AUTH_LOGIN_PROVIDERS":          "Способы входа в дашборд через запятую: password, oidc, ldap.",
	"AUTH_PASSWORD_LOCK_FOR":        "На сколько блокируется аккаунт после серии неудачных входов.",
	"AUTH_PASSWORD_MAX_FAILURES":    "Сколько неудачных входов подряд блокируют аккаунт.",
	"AUTH_SESSION_SECRET":           "Секрет подписи cookie сессии дашборда (от 32 символов); обязателен, когда включён вход в дашборд.",
	"AUTH_SESSION_TTL":              "Срок жизни сессии дашборда.",
	"BLOB_DISK_DIR":                 "Каталог тел на диске (пресет disk).",
	"BLOB_DRIVER":                   "Хранилище тел: disk, postgres или s3.",
	"BLOB_INLINE_MAX":               "Тела меньше этого размера хранятся в строке метаданных, а не в хранилище тел.",
	"BLOB_S3_ACCESS_KEY":            "Ключ доступа к S3 (пресет s3).",
	"BLOB_S3_BUCKET":                "Бакет S3.",
	"BLOB_S3_ENDPOINT":              "Адрес S3-совместимого хранилища.",
	"BLOB_S3_PATH_STYLE":            "Использовать path-style адресацию (http://host/bucket/key) — нужно для MinIO и Ceph.",
	"BLOB_S3_REGION":                "Регион S3.",
	"BLOB_S3_SECRET_KEY":            "Секретный ключ S3.",
	"BUILD_EXECUTOR":                "Кто рендерит: local (в процессе воркера) или k8sjob (Job в кластере).",
	"BUILD_K8S_IMAGE_PULL_SECRETS":  "Имена Secret'ов для pulls образов Job'ов рендера (приватный форк пакетов).",
	"BUILD_K8S_NAMESPACE":           "Пространство, в котором воркер создаёт Job'ы рендера.",
	"BUILD_K8S_RENDERER_IMAGE":      "Образ с Quarto для контейнера render (по умолчанию из чарта).",
	"BUILD_K8S_SERVICE_ACCOUNT":     "ServiceAccount Job'ов рендера; Role для создания Job'ы выдаёт воркеру чарт.",
	"BUILD_K8S_TRANSFER_IMAGE":      "Образ для контейнеров fetch и upload.",
	"BUILD_MAX_RUNNING":             "Сколько сборок воркер выполняет одновременно.",
	"BUILD_POLL_INTERVAL":           "Как часто воркер опрашивает очередь.",
	"BUILD_QUARTO_BIN":              "Исполняемый файл Quarto для исполнителя local.",
	"BUILD_RENDER_TIMEOUT":          "Сколько может длиться один рендер.",
	"BUILD_STAGING_TTL":             "Сколько ждать завершения загрузки исходника, прежде чем пометить сборку failed.",
	"BUILD_TOTAL_DEADLINE":          "Предел всей сборки от старта до результата.",
	"BUILD_TRANSFER_URL":            "Адрес внутреннего API, куда Job'ы сдают результаты (для исполнителя k8sjob).",
	"BUILD_VENDOR_DIR":              "Каталог с закреплёнными JS-ассетами (Plotly, Vega, MathJax) для страниц; в образе — /opt/vendor.",
	"BUILD_WRAPPER":                 "Обёртка seccomp, запрещающая рендеру сеть (offline), если она есть в PATH.",
	"DEV_LOGIN_EMAIL":               "Вход без пароля для этого аккаунта — только на loopback, для разработки.",
	"LDAP_BASE_DN":                  "База поиска пользователей каталога.",
	"LDAP_BIND_DN":                  "DN сервисного аккаунта для поиска в каталоге.",
	"LDAP_BIND_PASSWORD":            "Пароль сервисного аккаунта каталога (секретное).",
	"LDAP_GROUP_BASE_DN":            "База поиска групп.",
	"LDAP_GROUP_FILTER":             "Фильтр групп, в которых состоит пользователь (%s — его DN).",
	"LDAP_INSECURE_SKIP_VERIFY":     "Не проверять сертификат каталога (самоподписанный) — осознанный выбор.",
	"LDAP_ROLE_GROUPS":              "Соответствие групп ролям через запятую: ГРУППА=РОЛЬ.",
	"LDAP_STARTTLS":                 "Начинать TLS на ldap:// (по умолчанию включено).",
	"LDAP_URL":                      "Адрес каталога: ldap://host:389 или ldaps://host:636.",
	"LDAP_USER_FILTER":              "Фильтр поиска пользователя (%s — то, что введено в поле «Имя пользователя»).",
	"LISTEN_ADDR":                   "Адрес, на котором сервис слушает HTTP.",
	"LOG_LEVEL":                     "Уровень журнала: debug, info, warn, error.",
	"MAX_ARTIFACTS_PER_USER":        "Квота: артефактов у одного владельца.",
	"MAX_BYTES_PER_USER":            "Квота: байты тел (исходники и результаты) у одного владельца.",
	"MAX_HTML_BYTES":                "Максимальный размер готовой страницы.",
	"MAX_QUEUED":                    "Сколько сборок аккаунта могут ждать в очереди; сверх — busy с Retry-After.",
	"MAX_SOURCE_BYTES":              "Максимальный размер загрузки.",
	"MAX_VERSIONS_PER_ARTIFACT":     "Сколько ревизий артефакта хранят содержимое (0 — без лимита).",
	"META_DRIVER":                   "Хранилище метаданных: sqlite или postgres.",
	"META_POSTGRES_DSN":             "Строка подключения PostgreSQL (пресет postgres).",
	"META_SQLITE_PATH":              "Файл базы SQLite (пресет по умолчанию).",
	"OIDC_ALLOW_SIGNUP":             "Создавать аккаунт при первом входе через IdP.",
	"OIDC_CLIENT_ID":                "Client ID у провайдера OIDC.",
	"OIDC_CLIENT_SECRET":            "Секрет клиента OIDC (секретное).",
	"OIDC_ISSUER":                   "Issuer провайдера OIDC (например, realm Keycloak).",
	"OIDC_ROLE_CLAIM":               "Claim с ролями/группами (строка или массив строк).",
	"OIDC_SCOPES":                   "Области запроса у провайдера OIDC.",
	"PUBLIC_BASE_URL":               "Публичный origin сервиса; обязателен для serve.",
	"PUBLIC_HOSTS":                  "Хосты, где доступен только reader (через запятую); первый — адрес документов в ссылках.",
	"RATELIMIT_API":                 "Запросов к /api/v1 на клиента за окно (0 — без лимита).",
	"RATELIMIT_LOGIN":               "Попыток входа на клиента за окно (0 — без лимита).",
	"RATELIMIT_MCP":                 "Запросов к /mcp на клиента за окно (0 — без лимита); запросы без токена считаются по адресу.",
	"RATELIMIT_WINDOW":              "Окно лимитов запросов.",
	"RETENTION_AUDIT":               "Сколько хранить записи аудита действий (0 — вечно).",
	"RETENTION_CLOSED_ARTIFACTS":    "Окно восстановления закрытой ссылки; затем артефакт удаляется насовсем.",
	"RETENTION_FAILED_BUILDS":       "Сколько хранить тело и текст ошибки неудачных сборок (0 — вечно).",
	"RETENTION_INTERVAL":            "Период прохода обслуживания воркера (0 — выключен).",
	"RETENTION_ORPHAN_GRACE":        "Сколько живёт объект хранилища без ссылок, прежде чем проход его удалит.",
	"RETRY_AFTER":                   "Значение Retry-After у ответа busy.",
	"TRANSFER_SECRET":               "Секрет подписи capability-токенов Job'ов рендера (от 32 символов); нужен в режиме cluster.",
	"TRUSTED_PROXIES":               "Сети прокси (CIDR, через запятую), чей X-Forwarded-For называет клиента.",
	"WORKER_LISTEN_ADDR":            "Адрес, на котором воркер отдаёт /metrics; пусто — выключено.",
}

// descriptionsEn is the English table for config.en.md: the same keys as
// descriptions, in ASD-STE100 style; names of settings, commands and values
// stay as they are.
var descriptionsEn = map[string]string{
	"AUTH_ADMIN_EMAILS":             "Administrator addresses (comma-separated); they add to the roles from the IdP groups.",
	"AUTH_BOOTSTRAP_ADMIN_EMAIL":    "Email of the first administrator, created at startup; set it together with the password.",
	"AUTH_BOOTSTRAP_ADMIN_PASSWORD": "Password of the first administrator (the chart takes it from a Secret); do not write it in values.",
	"AUTH_LOGIN_PROVIDERS":          "Dashboard login methods, comma-separated: password, oidc, ldap.",
	"AUTH_PASSWORD_LOCK_FOR":        "How long the account stays locked after a series of failed logins.",
	"AUTH_PASSWORD_MAX_FAILURES":    "How many failed logins in a row lock the account.",
	"AUTH_SESSION_SECRET":           "Secret that signs the dashboard session cookie (32 characters or more); required when dashboard login is enabled.",
	"AUTH_SESSION_TTL":              "Lifetime of the dashboard session.",
	"BLOB_DISK_DIR":                 "Directory for the bodies on disk (preset disk).",
	"BLOB_DRIVER":                   "Body storage: disk, postgres or s3.",
	"BLOB_INLINE_MAX":               "Bodies smaller than this size are stored in the metadata row, not in the body storage.",
	"BLOB_S3_ACCESS_KEY":            "S3 access key (preset s3).",
	"BLOB_S3_BUCKET":                "S3 bucket.",
	"BLOB_S3_ENDPOINT":              "Address of the S3-compatible storage.",
	"BLOB_S3_PATH_STYLE":            "Use path-style addressing (http://host/bucket/key); MinIO and Ceph need it.",
	"BLOB_S3_REGION":                "S3 region.",
	"BLOB_S3_SECRET_KEY":            "S3 secret key.",
	"BUILD_EXECUTOR":                "The executor that renders: local (in the worker process) or k8sjob (a Job in the cluster).",
	"BUILD_K8S_IMAGE_PULL_SECRETS":  "Names of the Secrets for the image pulls of the render Jobs (a private package mirror).",
	"BUILD_K8S_NAMESPACE":           "Namespace where the worker creates the render Jobs.",
	"BUILD_K8S_RENDERER_IMAGE":      "Image with Quarto for the render container (the default comes from the chart).",
	"BUILD_K8S_SERVICE_ACCOUNT":     "ServiceAccount of the render Jobs; the chart gives the worker the Role to create a Job.",
	"BUILD_K8S_TRANSFER_IMAGE":      "Image for the fetch and upload containers.",
	"BUILD_MAX_RUNNING":             "How many builds the worker runs at the same time.",
	"BUILD_POLL_INTERVAL":           "How often the worker polls the queue.",
	"BUILD_QUARTO_BIN":              "Quarto executable for the local executor.",
	"BUILD_RENDER_TIMEOUT":          "How long one render can take.",
	"BUILD_STAGING_TTL":             "How long to wait for the source upload to complete before the build is marked failed.",
	"BUILD_TOTAL_DEADLINE":          "Limit for the whole build, from the start to the result.",
	"BUILD_TRANSFER_URL":            "Address of the internal API where the Jobs deliver results (for the k8sjob executor).",
	"BUILD_VENDOR_DIR":              "Directory with the pinned JS assets (Plotly, Vega, MathJax) for pages; in the image it is /opt/vendor.",
	"BUILD_WRAPPER":                 "The seccomp wrapper that denies network to the render (offline), when it is in PATH.",
	"DEV_LOGIN_EMAIL":               "Passwordless login for this account; loopback only, for development.",
	"LDAP_BASE_DN":                  "Base DN for the user search in the directory.",
	"LDAP_BIND_DN":                  "DN of the service account for searches in the directory.",
	"LDAP_BIND_PASSWORD":            "Password of the directory service account (secret).",
	"LDAP_GROUP_BASE_DN":            "Base DN for the group search.",
	"LDAP_GROUP_FILTER":             "Filter for the groups of the user (%s is the user DN).",
	"LDAP_INSECURE_SKIP_VERIFY":     "Do not verify the certificate of the directory (self-signed); make this choice deliberately.",
	"LDAP_ROLE_GROUPS":              "Group-to-role mapping, comma-separated: GROUP=ROLE.",
	"LDAP_STARTTLS":                 "Start TLS on ldap:// (enabled by default).",
	"LDAP_URL":                      "Directory address: ldap://host:389 or ldaps://host:636.",
	"LDAP_USER_FILTER":              "User search filter (%s is the text from the \"Username\" field).",
	"LISTEN_ADDR":                   "Address where the service listens for HTTP.",
	"LOG_LEVEL":                     "Log level: debug, info, warn, error.",
	"MAX_ARTIFACTS_PER_USER":        "Quota: artifacts per owner.",
	"MAX_BYTES_PER_USER":            "Quota: body bytes (sources and results) per owner.",
	"MAX_HTML_BYTES":                "Maximum size of the finished page.",
	"MAX_QUEUED":                    "How many builds of one account can wait in the queue; above that the answer is busy with Retry-After.",
	"MAX_SOURCE_BYTES":              "Maximum size of the upload.",
	"MAX_VERSIONS_PER_ARTIFACT":     "How many revisions of an artifact keep their content (0: no limit).",
	"META_DRIVER":                   "Metadata storage: sqlite or postgres.",
	"META_POSTGRES_DSN":             "PostgreSQL connection string (preset postgres).",
	"META_SQLITE_PATH":              "SQLite database file (the default preset).",
	"OIDC_ALLOW_SIGNUP":             "Create the account at the first login through the IdP.",
	"OIDC_CLIENT_ID":                "Client ID at the OIDC provider.",
	"OIDC_CLIENT_SECRET":            "OIDC client secret (secret).",
	"OIDC_ISSUER":                   "Issuer of the OIDC provider (for example, a Keycloak realm).",
	"OIDC_ROLE_CLAIM":               "Claim with the roles or groups (a string or an array of strings).",
	"OIDC_SCOPES":                   "Scopes requested from the OIDC provider.",
	"PUBLIC_BASE_URL":               "Public origin of the service; required for serve.",
	"PUBLIC_HOSTS":                  "Hosts where only the reader is available (comma-separated); the first one is the document address in links.",
	"RATELIMIT_API":                 "Requests to /api/v1 per client per window (0: no limit).",
	"RATELIMIT_LOGIN":               "Login attempts per client per window (0: no limit).",
	"RATELIMIT_MCP":                 "Requests to /mcp per client per window (0: no limit); requests without a token count by address.",
	"RATELIMIT_WINDOW":              "Window of the request limits.",
	"RETENTION_AUDIT":               "How long to keep audit entries (0: forever).",
	"RETENTION_CLOSED_ARTIFACTS":    "Recovery window of a closed link; after that the artifact is deleted for good.",
	"RETENTION_FAILED_BUILDS":       "How long to keep the body and the error text of failed builds (0: forever).",
	"RETENTION_INTERVAL":            "Period of the worker maintenance pass (0: off).",
	"RETENTION_ORPHAN_GRACE":        "How long a storage object lives without references before the pass deletes it.",
	"RETRY_AFTER":                   "Retry-After value of the busy answer.",
	"TRANSFER_SECRET":               "Secret that signs the capability tokens of the render Jobs (32 characters or more); the cluster mode needs it.",
	"TRUSTED_PROXIES":               "Proxy networks (CIDR, comma-separated) whose X-Forwarded-For names the client.",
	"WORKER_LISTEN_ADDR":            "Address where the worker serves /metrics; empty: off.",
}

// configTexts is the prose of one language of the settings page: the rows come
// from the code and from the descriptions table of that language, the page
// frame from here.
type configTexts struct {
	title, intro string // the front matter title and the line under the notice
	lead, source string // the two paragraphs before the table
	header       string // the table header with its separator line

	presetsTitle, presetsHeader string
	presets                     [3]string // one storage preset per row
	quotaTitle, quotaBody       string
}

var configRu = configTexts{
	title:         "Настройки AIFOLIO_*",
	intro:         "Все переменные окружения, которые читает сервис: значение по умолчанию, смысл и проверка при старте.",
	lead:          "Каждая настройка сервиса — переменная окружения с префиксом \u0060AIFOLIO_\u0060. В Helm-чарте почти у каждой есть поле (см. [Справочник чарта]({{< relref \"/docs/reference/chart.md\" >}})); любая не-секретная может идти через \u0060config\u0060, а секретные — ключами \u0060AIFOLIO_*\u0060 в Secret приложения. Невалидная конфигурация останавливает запуск с перечнем ошибок.",
	source:        "Имена и значения по умолчанию прочитаны из \u0060internal/config/config.go\u0060; «Проверка» — сообщение, с которым сервис откажется стартовать.",
	header:        "| Переменная | По умолчанию | Смысл | Проверка |\n|---|---|---|---|\n",
	presetsTitle:  "Пресеты хранения",
	presetsHeader: "| Пресет | Переменные | Когда |\n|---|---|---|\n",
	presets: [3]string{
		"| SQLite + диск (по умолчанию) | \u0060AIFOLIO_META_DRIVER=sqlite\u0060, \u0060AIFOLIO_BLOB_DRIVER=disk\u0060 | разработка, один узел |\n",
		"| Postgres (метаданные) + S3 | \u0060AIFOLIO_META_DRIVER=postgres\u0060, \u0060AIFOLIO_BLOB_DRIVER=s3\u0060 | прод; исходники и HTML в бакете |\n",
		"| Всё в Postgres | \u0060AIFOLIO_META_DRIVER=postgres\u0060, \u0060AIFOLIO_BLOB_DRIVER=postgres\u0060 | нет S3, скромные объёмы |\n",
	},
	quotaTitle: "Что считает квота",
	quotaBody:  "Исходник списывается при публикации и при каждом обновлении, результат рендера — при успехе сборки; у \u0060html\u0060 одно тело на ревизию — списывается один раз ([Квоты и лимиты]({{< relref \"/docs/learn/quotas.md\" >}})).\n",
}

var configEn = configTexts{
	title:         "AIFOLIO_* settings",
	intro:         "All environment variables that the service reads: the default value, the meaning and the check at startup.",
	lead:          "Each service setting is an environment variable with the prefix \u0060AIFOLIO_\u0060. In the Helm chart most settings have a field (see the [chart reference]({{< relref \"/docs/reference/chart.md\" >}})); any non-secret setting can go through \u0060config\u0060, and secret settings go as \u0060AIFOLIO_*\u0060 keys in the application Secret. An invalid configuration stops the startup with a list of errors.",
	source:        "The names and the default values are read from \u0060internal/config/config.go\u0060; \u0060Validation\u0060 is the message that stops the service at startup.",
	header:        "| Variable | Default | Meaning | Validation |\n|---|---|---|---|\n",
	presetsTitle:  "Storage presets",
	presetsHeader: "| Preset | Variables | When |\n|---|---|---|\n",
	presets: [3]string{
		"| SQLite + disk (default) | \u0060AIFOLIO_META_DRIVER=sqlite\u0060, \u0060AIFOLIO_BLOB_DRIVER=disk\u0060 | development, one node |\n",
		"| Postgres (metadata) + S3 | \u0060AIFOLIO_META_DRIVER=postgres\u0060, \u0060AIFOLIO_BLOB_DRIVER=s3\u0060 | production; sources and HTML in a bucket |\n",
		"| All in Postgres | \u0060AIFOLIO_META_DRIVER=postgres\u0060, \u0060AIFOLIO_BLOB_DRIVER=postgres\u0060 | no S3, small volumes |\n",
	},
	quotaTitle: "What the quota counts",
	quotaBody:  "The service counts the source at publication and at each update; it counts the render result when the build succeeds. An \u0060html\u0060 artifact has one body per revision, so the service counts it once ([Quotas and limits]({{< relref \"/docs/learn/quotas.md\" >}})).\n",
}

// body renders the page from the texts of one language: two paragraphs, the
// settings table, the presets and the quota note.
func (x configTexts) body(cfg *Config, settings []setting, validations map[string][]string, desc map[string]string) string {
	var b strings.Builder
	b.WriteString(x.lead + "\n\n")
	b.WriteString(x.source + "\n\n")
	b.WriteString(x.header)
	for _, s := range settings {
		suffix := strings.TrimPrefix(s.env, EnvPrefix)
		b.WriteString("| \u0060" + s.env + "\u0060 | " + defaultValue(cfg, s.path, suffix) + " | " + desc[suffix] + " | " + strings.Join(validations[s.env], "; ") + " |\n")
	}
	b.WriteString("\n## " + x.presetsTitle + "\n\n" + x.presetsHeader)
	for _, row := range x.presets {
		b.WriteString(row)
	}
	b.WriteString("\n## " + x.quotaTitle + "\n\n" + x.quotaBody)
	return b.String()
}

// setting is one environment variable as the code reads it.
type setting struct {
	env, path string // AIFOLIO_… and the field path inside Config
}

// TestReferenceConfig renders the settings reference twice, in Russian and in
// English: names and defaults come from config.go and from Load() itself,
// descriptions from the two tables above; validation messages from Validate.
func TestReferenceConfig(t *testing.T) {
	settings := readSettings(t, "config.go")
	known := map[string]bool{}
	for _, s := range settings {
		known[strings.TrimPrefix(s.env, EnvPrefix)] = true
	}
	for _, table := range []struct {
		name string
		rows map[string]string
	}{{"descriptions", descriptions}, {"descriptionsEn", descriptionsEn}} {
		for _, s := range settings {
			if _, ok := table.rows[strings.TrimPrefix(s.env, EnvPrefix)]; !ok {
				t.Errorf("%s has no description in %s (docs_test.go)", s.env, table.name)
			}
		}
		for name := range table.rows {
			if !known[name] {
				t.Errorf("%s names %s, which config.go does not read", table.name, name)
			}
		}
	}
	validations := readValidations(t, "config.go")

	// Defaults: the code's own, with the environment cleared.
	saved := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok && strings.HasPrefix(k, EnvPrefix) {
			saved[k] = v
			os.Unsetenv(k)
		}
	}
	cfg, err := Load()
	for k, v := range saved {
		os.Setenv(k, v)
	}
	if err != nil {
		t.Fatal(err)
	}

	docsref.Check(t, "TestReferenceConfig", "config.md", docsref.Page(configRu.title, 42, "TestReferenceConfig", configRu.intro, configRu.body(cfg, settings, validations, descriptions)))
	docsref.Check(t, "TestReferenceConfig", "config.en.md", docsref.PageEn(configEn.title, 42, "TestReferenceConfig", configEn.intro, configEn.body(cfg, settings, validations, descriptionsEn)))
}

// readSettings finds every environment read in the file: str, list and pairs
// calls, and the parser's integer, duration and boolean, in source order, each
// with the field of Config it lands in.
func readSettings(t *testing.T, file string) []setting {
	t.Helper()
	fset := token.NewFileSet()
	f, err := goparser.ParseFile(fset, file, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []setting
	seen := map[string]bool{}
	// callName returns the setting name when expr is a read of the environment.
	var callName func(expr ast.Expr) (string, bool)
	callName = func(expr ast.Expr) (string, bool) {
		for { // unwrap conversions such as int(p.integer(...))
			call, ok := expr.(*ast.CallExpr)
			if !ok {
				return "", false
			}
			if ident, ok := call.Fun.(*ast.Ident); ok && ident.Name == "int" && len(call.Args) == 1 {
				expr = call.Args[0]
				continue
			}
			fn := ""
			switch fun := call.Fun.(type) {
			case *ast.Ident:
				fn = fun.Name
			case *ast.SelectorExpr:
				fn = fun.Sel.Name
			}
			switch fn {
			case "str", "list", "pairs", "integer", "duration", "boolean":
			default:
				// A wrapper such as strings.TrimRight(str("…"), "/"): the read is
				// nested in an argument.
				for _, arg := range call.Args {
					if name, ok := callName(arg); ok {
						return name, true
					}
				}
				return "", false
			}
			if len(call.Args) == 0 {
				return "", false
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return "", false
			}
			name, err := strconv.Unquote(lit.Value)
			if err != nil {
				return "", false
			}
			return name, true
		}
	}
	// valueExpr handles the right-hand side: a call that reads the
	// environment, or a composite literal whose keys name the inner fields.
	var valueExpr func(expr ast.Expr, path string)
	valueExpr = func(expr ast.Expr, path string) {
		switch e := expr.(type) {
		case *ast.CallExpr:
			if name, ok := callName(e); ok && !seen[name] {
				seen[name] = true
				out = append(out, setting{env: EnvPrefix + name, path: path})
			}
		case *ast.CompositeLit:
			for _, elt := range e.Elts {
				kv, ok := elt.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				key, ok := kv.Key.(*ast.Ident)
				if !ok {
					continue
				}
				valueExpr(kv.Value, path+"."+key.Name)
			}
		}
	}
	// Only Load() reads settings; every assignment to c.Field (or to a field
	// of a composite literal assigned to it) is one.
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Body == nil || fn.Name.Name != "Load" {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			e, ok := n.(*ast.AssignStmt)
			if !ok || len(e.Lhs) != 1 || len(e.Rhs) != 1 {
				return true
			}
			sel, ok := e.Lhs[0].(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if base, ok := sel.X.(*ast.Ident); ok && base.Name == "c" {
				valueExpr(e.Rhs[0], sel.Sel.Name)
			}
			return true
		})
	}
	if len(out) < 50 {
		t.Fatalf("found only %d settings in %s: the walker lost some", len(out), file)
	}
	return out
}

var envInMessage = regexp.MustCompile(EnvPrefix + "[A-Z0-9_]+")

// readValidations collects the messages Validate can fail with, per setting.
func readValidations(t *testing.T, file string) map[string][]string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := goparser.ParseFile(fset, file, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	var msgs []string
	ast.Inspect(f, func(n ast.Node) bool {
		switch e := n.(type) {
		case *ast.CallExpr:
			if ident, ok := e.Fun.(*ast.Ident); ok && ident.Name == "need" && len(e.Args) == 2 {
				if lit, ok := e.Args[1].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if s, err := strconv.Unquote(lit.Value); err == nil {
						msgs = append(msgs, s)
					}
				}
			}
		case *ast.BinaryExpr:
			// errs = append(errs, "AIFOLIO_… must …")
			if e.Op == token.ADD || e.Op == token.ASSIGN {
				if lit, ok := e.Y.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if s, err := strconv.Unquote(lit.Value); err == nil && strings.Contains(s, EnvPrefix) {
						msgs = append(msgs, s)
					}
				}
			}
		}
		return true
	})
	seen := map[string]bool{}
	for _, m := range msgs {
		for _, env := range envInMessage.FindAllString(m, -1) {
			if !seen[env+"|"+m] {
				seen[env+"|"+m] = true
				out[env] = append(out[env], m)
			}
		}
	}
	for env := range out {
		sort.Slice(out[env], func(i, j int) bool { return out[env][i] < out[env][j] })
	}
	return out
}

// defaultValue formats the field the setting lands in, as Load() computed it.
func defaultValue(cfg *Config, path, suffix string) string {
	v := reflect.ValueOf(cfg).Elem()
	for _, name := range strings.Split(path, ".") {
		if name == "" || !v.IsValid() {
			return "—"
		}
		if v.Kind() == reflect.Ptr {
			if v.IsNil() {
				return "—"
			}
			v = v.Elem()
		}
		v = v.FieldByName(name)
	}
	if !v.IsValid() {
		return "—"
	}
	switch v.Kind() {
	case reflect.String:
		if v.String() == "" {
			return "—"
		}
		return "\u0060" + v.String() + "\u0060"
	case reflect.Int, reflect.Int64:
		n := v.Int()
		if strings.HasSuffix(suffix, "_BYTES") || strings.HasSuffix(suffix, "_SIZE") {
			return fmt.Sprintf("%d MiB", n>>20)
		}
		if strings.HasSuffix(suffix, "INLINE_MAX") {
			return fmt.Sprintf("%d KiB", n>>10)
		}
		return strconv.FormatInt(n, 10)
	case reflect.Bool:
		return strconv.FormatBool(v.Bool())
	case reflect.Slice, reflect.Map:
		return "—"
	}
	if d, ok := v.Interface().(time.Duration); ok {
		s := d.String()
		s = strings.TrimSuffix(s, "0s")
		s = strings.ReplaceAll(s, "0m", "")
		if s == "" {
			s = "0"
		}
		return "\u0060" + s + "\u0060"
	}
	return "—"
}

var _ = json.Marshal
