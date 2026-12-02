# Локальная демонстрация Nesting Optimizer

Запускайте из корня отдельной копии репозитория. Подготовьте Docker Compose, свободный loopback-порт, браузер и место для выделенного демонстрационного тома. Для примеров ниже порт UI 18120. Подберите другой свободный порт при необходимости и задайте такой же в Origin.

Создайте новый файл конфигурации с синтетическими секретами. Откройте свежий терминал без унаследованных `STACK_*`, `COMPOSE_*` и `NESTING_*` настроек. Сохраните путь к конфигурации и имя проекта для последующей остановки и повторного запуска.

```bash
umask 077
demo_env=$(mktemp)
demo_project="nesting-demo-$(openssl rand -hex 5)"
demo_port=18120
{
  printf 'STACK_DB_NAME=nesting_demo\nSTACK_DB_USER=nesting_demo\n'
  printf 'STACK_DB_PASSWORD=%s\n' "$(openssl rand -hex 32)"
  printf 'STACK_JWT_ACCESS_SECRET=%s\n' "$(openssl rand -hex 32)"
  printf 'STACK_JWT_REFRESH_SECRET=%s\n' "$(openssl rand -hex 32)"
  printf 'STACK_UI_PORT=%s\nSTACK_BROWSER_ORIGIN=http://localhost:%s\n' "$demo_port" "$demo_port"
} > "$demo_env"
dc() { docker compose -p "$demo_project" -f compose.local.yml --env-file "$demo_env" "$@"; }

dc --profile tools build
dc up -d --wait postgres
dc --profile tools run --rm --no-deps migrate check
dc --profile tools run --rm --no-deps migrate up
dc --profile tools run --rm --no-deps migrate status
dc up -d --wait api frontend
dc ps
curl --fail --silent "http://localhost:$demo_port/"
```

Команда `check` должна подтвердить host `postgres`, port `5432`, базу и роль `nesting_demo`, схему `public` и PostGIS. `up --wait` дожидается healthcheck. Внешняя точка входа для браузера — `http://localhost:18120`. Хост написан именно как `localhost`, чтобы совпасть с Origin.

1. Зарегистрируйте отдельного демонстрационного пользователя и войдите. Для защиты используйте вымышленные контакты.
2. Создайте поверхность 100 × 100 и лекало 10 × 10 в библиотеке. Создайте проект и добавьте оба экземпляра в проект.
3. Откройте страницу раскроя, добавьте одно лекало вручную. Переместите его в пределах поверхности и перезагрузите страницу для проверки сохранения.
4. Запустите Baseline с количеством 2 и углами 0° и 90°. Для первого демонстрационного прогона отключите сохранение предыдущих размещений. Проверьте два размещения и запись `completed` в истории.
5. Экспортируйте SVG и JSON. Откройте оба файла и сверяйте форму и координаты с полотном. При желании покажите сравнение с NFP Greedy на том же входе.
6. Выйдите из аккаунта. Остановите только выделенный проект командой `dc stop`. Она сохраняет данные. Для повторного запуска в той же конфигурации используйте `dc up -d --wait postgres api frontend`.

Локальный демостенд использует HTTP. Swagger доступен по `/swagger/index.html` при обращении непосредственно к API. В обычной контейнерной конфигурации порт API наружу не опубликован. Перед изменением рабочей установки нужны отдельное согласование, проверенный target и проверенная резервная копия.
