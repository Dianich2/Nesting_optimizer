# Локальная Docker-инфраструктура

Это сценарии разработки и демонстрации, не production deployment. Алгоритмы,
геометрия, API и retention не меняются. Старый Go/Vite workflow сохранён.

## Go/Vite на хосте, PostGIS в Docker

В `backend` по-прежнему используется `docker-compose.yml`, сервис `postgres`,
контейнер `nesting_postgres` и том `backend_nesting_pg_data`. Их имена не изменены.
Новые запуски публикуют5435 только на127.0.0.1; healthcheck проверяет TCP/PostGIS. Уже запущенный старый контейнер не
переcоздаётся изменением файла: его прежняя публикация может оставаться внешней
до отдельно согласованного обновления.

Создайте `backend/.env` из `.env.example` для **своей** локальной БД, затем:

```sh
cd backend
docker compose up -d --wait postgres
make migrate-check EXPECT_HOST=localhost EXPECT_PORT=5435 EXPECT_DATABASE=nesting_optimizer EXPECT_USER=postgres
make migrate-status EXPECT_HOST=localhost EXPECT_PORT=5435 EXPECT_DATABASE=nesting_optimizer EXPECT_USER=postgres
# Только после проверки целевой БД и резервной копии существующей установки:
make migrate-up EXPECT_HOST=localhost EXPECT_PORT=5435 EXPECT_DATABASE=nesting_optimizer EXPECT_USER=postgres
go run ./cmd/api
# В другом терминале: cd frontend && npm ci && npm run dev
```

Make больше не интерпретирует DB_PASSWORD как Make/shell-код и не строит DSN
конкатенацией. `cmd/migrate` формирует URL через net/url и передаёт DSN Goose
только через окружение. Перед подключением требуется точное совпадение DB_HOST,
DB_PORT, DB_NAME и DB_USER с явно заданными EXPECT_HOST/EXPECT_PORT/EXPECT_DATABASE/
EXPECT_USER; EXPECT_SCHEMA по умолчанию public. Host сравнивается буквально:
localhost и 127.0.0.1 не взаимозаменяемы. Затем read-only транзакция проверяет
фактические БД, роль, активную схему и PostGIS. Отчёт показывает также серверный
адрес/порт: при Docker NAT серверный порт 5432 отличается от ожидаемого порта хоста.
Эти требования действуют для всех команд, включая status.

Make по умолчанию явно читает backend/.env; отсутствующий или нечитаемый файл —
ошибка до подключения, без fallback на окружение. Другой файл задаётся через
`MIGRATIONS_ENV_FILE=/absolute/path/other.env`. Файл — отдельный источник DB_*
с сохранением стандартных defaults DBConfig, без экспорта остальных переменных;
DB_* из окружения его не перекрывают. Рабочий .env менять не требуется.
Для конфигурации только из окружения задайте `MIGRATIONS_ENV_FILE=` в Make
или запускайте cmd/migrate без -env-file. В этом режиме .env не загружается.
Пустой явно переданный -env-file отклоняется.

Дочерний Goose v3.29.0 всегда запускается с -env=none, фиксированными каталогом
и таблицей goose_db_version; посторонние GOOSE_* из окружения отфильтровываются.
После команды разрешены только: для up-to/down-to одно неотрицательное десятичное
число версии; для check/up/down/status/version/reset дополнительных аргументов нет.
Передать флаги Goose, другой DSN, driver, каталог или таблицу после команды нельзя.
Пароль со спецсимволами в env-file заключайте в одинарные кавычки: они сохраняют
буквальные `$`, `#`, `?`, `@`, `/`, `%`, `+` и обратную косую черту.

Для host-команд нужен Goose v3.29.0. Его сборка требует Go1.26; уже собранному
бинарнику SDK не нужен. Само приложение требует Go1.25.7 и не зависит от
неявной автозагрузки toolchain в Docker. Make dev сохраняет последовательность
up/migrate/swag/run и теперь также требует явные EXPECT_HOST/EXPECT_PORT/EXPECT_DATABASE/EXPECT_USER.

## Полный opt-in стек

Файл `compose.local.yml` не использует container_name, external volumes или
рабочий backend/.env. Всегда задавайте отдельный project и отдельный env-file.
Из чистого checkout:

```sh
cp .env.stack.example .env.stack
# Замените демонстрационные пароли/ключи в .env.stack своими локальными значениями.
docker compose -p nesting-demo -f compose.local.yml --env-file .env.stack --profile tools build
docker compose -p nesting-demo -f compose.local.yml --env-file .env.stack up -d --wait postgres
docker compose -p nesting-demo -f compose.local.yml --env-file .env.stack --profile tools run --rm migrate check
docker compose -p nesting-demo -f compose.local.yml --env-file .env.stack --profile tools run --rm migrate up
docker compose -p nesting-demo -f compose.local.yml --env-file .env.stack --profile tools run --rm migrate status
docker compose -p nesting-demo -f compose.local.yml --env-file .env.stack up -d --wait api frontend
```

Откройте `http://localhost:8080`. Если меняете STACK_UI_PORT, согласованно поменяйте
STACK_BROWSER_ORIGIN. `127.0.0.1` и `localhost` — разные Origin: используйте
настроенный адрес. APP_ENV=local намеренно соответствует обычному HTTP demo;
production JWT/TLS/DB validation в приложении не ослаблялась.

Миграции **не запускаются** ни из API, ни обычным up. Сервис migrate имеет профиль
tools и запускается явным run. Внутри migrate используется только окружение,
с ожидаемыми host=postgres, port=5432, database/user из STACK_DB_*. API откажет
на несовместимой схеме. pg_isready и PostGIS healthcheck не подтверждают применённые миграции.

```mermaid
flowchart LR
    Browser["Browser: localhost:8080"] --> UI["frontend nginx:8080"]
    UI -->|"/api/; same origin"| API["api:8082"]
    API --> DB["postgres:5432"]
    Migration["explicit migrate profile"] --> DB
    DB --> Volume["project_postgres-data"]
```

Только UI опубликован на loopback. У API/DB нет host ports. Внутренние DB_HOST
postgres/DB_PORT5432 отличаются от5435/5436 существующих окружений. Сеть и том
имеют namespace выбранного project. Несколько экземпляров стека требуют разных
project и UI ports; не переиспользуйте имена рабочей инфраструктуры.

## Образы и runtime

Builder приложения — golang1.25.7-bookworm, GOTOOLCHAIN=local/CGO_ENABLED=0,
go.sum проверяется go mod verify, module/build cache отделены от runtime.
Для Goose3.29.0 используется отдельный golang1.26.2 builder. Frontend:
node24.22.2-bookworm-slim, npm ci и npm run build; runtime nginx1.30.8/alpine.
Backend runtime сохраняет Alpine3.22 с CA из закреплённого builder. Базовые образы
и Dockerfile frontend закреплены digest в Dockerfiles. PostGIS сохраняет ранее
использованный образ16-3.4 (PostgreSQL16.4), также по digest: это не обновление БД.
Теги сами по себе могут двигаться; digest фиксирует проверенный artifact.
Ветка Alpine3.22 сохраняет поддержку main до2027-05-01 согласно
[официальной таблице релизов](https://alpinelinux.org/releases/); это не утверждение
о production security всей установки.

API работает как65532:65532, nginx как101:101, ENTRYPOINT exec-form. Runtime не
содержит .env, Go/Node SDK, исходники, node_modules или тестовые endpoints.
Оба сервиса read-only с tmpfs /tmp; CA, DNS и HTTP проверены реальными контейнерами.
PostGIS использует штатный init и postgres-процесс: ему нужен writable named volume.
Стандартная bootstrap-роль PostGIS этого локального demo не является проектом
production-разграничения привилегий.

API healthcheck — отдельный маленький Go probe: /health плюс read-only проверка
БД/схемы. Публичный /health сохранил прежний контракт liveness. Frontend /healthz
проверяет только сервер статики. PostgreSQL healthcheck использует TCP и PostGIS,
не временный Unix-only init server. После outage API может оставаться живым, но
unhealthy; worker повторяет проходы и readiness восстанавливается после БД.

nginx сохраняет SPA fallback и путь /api/v1; ошибки API не подменяются SPA HTML.
Без авторизации неизвестный защищённый API может вернуть прежний401, с валидной
авторизацией404. Cookies, Origin/CSRF, refresh/logout проходят через same-origin.
Proxy read/send timeout140s ограничивает HTTP-транспорт. Оптимизация идёт в
Go Backend после подтверждения HTTP 202 и не зависит от соединения с nginx.
`proxy_next_upstream off` запрещает автоматические повторы POST. Docker DNS resolver
позволяет пережить пересоздание API. Штатный Vite proxy остаётся без изменений.

Compose задаёт API2CPU/1GiB, frontend0.5CPU/128MiB, PostgreSQL1CPU/512MiB;
это ограничения локального контейнерного сценария, не новые алгоритмические
бюджеты. Worker defaults сохраняются:15s/1h/720h/100/5s, enabled=true. Все
NESTING_* параметры передаются явно с defaults. API restart=no делает ошибку
schema guard видимой, PostgreSQL/frontend используют unless-stopped.
API stop_grace_period150s; frontend SIGQUIT/150s; БД60s. Воркер останавливается
до закрытия пула, HTTP drain сохраняет прежние гарантии.

## Наблюдение, остановка, восстановление

```sh
docker compose -p nesting-demo -f compose.local.yml --env-file .env.stack ps
docker compose -p nesting-demo -f compose.local.yml --env-file .env.stack logs --tail 100 api frontend
docker compose -p nesting-demo -f compose.local.yml --env-file .env.stack stop frontend api
# Перезапуск сохраняет данные и permanent UUID:
docker compose -p nesting-demo -f compose.local.yml --env-file .env.stack up -d --wait api frontend
# Удаление контейнеров/сети БЕЗ удаления тома:
docker compose -p nesting-demo -f compose.local.yml --env-file .env.stack down
```

Не используйте глобальные prune, kill/restart и чужие env/project. Перед удалением
временного тома проверьте его label com.docker.compose.project, контейнеры и mounts.
Только для заведомо временного собственного проекта после такой проверки допустим
тот же явный compose command с down --volumes. Это уничтожит данные именно этого
проекта. Не выполняйте эту операцию для существующей установки.

Перед обновлением существующей установки нужна защищённая резервная копия БД и
проверка восстановления в отдельном окружении. Volume recreation не заменяет
backup. Полный payload после compaction не восстанавливается Down; миграция
maintenance отказывает при purged rows. Старый API на такой схеме не является
безопасным rollback. API не применяет миграции автоматически.

## Проверки

`playwright.docker.config.mjs` запускает отдельный opt-in smoke против production
образов без mocks/test endpoints, например:

```sh
cd frontend
NESTING_DOCKER_URL=http://localhost:8080 NESTING_API_TARGET=http://localhost:8080 \
 E2E_CHROME=/usr/bin/google-chrome npm run test:e2e -- --config playwright.docker.config.mjs
```

Основной Playwright config исключает docker.spec.mjs и сохраняет старую
диагностическую test API оснастку только в test executable. Общие unit/race,
PostGIS и прежние E2E запускаются отдельно. Длинные нагрузочные/профилирующие
эксперименты не входят в Docker smoke. Контролируемый125s proxy probe — проверка
сетевого deadline/grace, а не утверждение, что алгоритм должен вычислять125s.

Для browser smoke нужны Node24, npm ci и Chromium либо E2E_CHROME с абсолютным
путём к установленному Chrome (в примере /usr/bin/google-chrome).
Оба адреса должны совпадать: конфигурация отклоняет случайно выбранный другой API.
Этот smoke создаёт синтетические записи и предназначен только для отдельной
демонстрационной/тестовой БД, не для рабочей установки.
