# Аудит безопасности Docker-образа

Дата аудита: 30.12.2026. Инструмент: Trivy 0.77.0 (база уязвимостей Debian), сборка
`docker build --pull`, сравнение образов «до/после». Production и опубликованные
образы GHCR при аудите не изменялись.

## Состав образа и базы

Итоговый образ собирается в несколько стадий; в него попадают только статический
Go-бинарник `runeamp`, вспомогательный `runeamp-archive-reader` (C + libarchive),
статические файлы веб-интерфейса и runtime-пакеты Debian:

- `web` — `node:22-trixie-slim` (сборка веб-интерфейса, в итоговый образ не входит);
- `build` — `golang:1.26-trixie` (статический бинарник, `CGO_ENABLED=0`);
- `archive` — `golang:1.26-trixie` + `libarchive-dev` (сборка reader под libarchive trixie);
- runtime — `debian:trixie-slim` (Debian 13.8), пакеты `ffmpeg`, `libarchive13t64`,
  `ca-certificates`, пользователь UID/GID 10001.

Runtime-процесс один, без root, без caps (в `compose.yaml`: `read_only`, `cap_drop: ALL`,
`no-new-privileges`). Node и Go в итоговый образ не входят, но их версии проверены:
Node 22 LTS и Go 1.26 получают актуальные security-патчи (на дату аудита
Node 22.24.0 и Go 1.26.12). Мажорные обновления Node/Go и зависимости приложения не
делались: известных уязвимостей в Go-бинарнике нет (`gobinary` — 0 находок),
`npm audit` — 0 уязвимостей, а смена мажоров не требуется для устранения находок.

## Что изменено

- Runtime перенесён с `debian:bookworm-slim` (oldstable) на `debian:trixie-slim`
  (текущий stable): `ffmpeg` 5.1.9 → 7.1.6-0+deb13u1, `libarchive` 3.6.2 → 3.7.4,
  `glibc` 2.36 → 2.41, `zlib` 1.2.13 → 1.3.1.
- Стадия `archive` переведена на `golang:1.26-trixie`, чтобы `libarchive-dev` и
  динамическая библиотека в runtime были одной версии; пакет в runtime —
  `libarchive13t64`.
- Build-стадии `web` и `build` переведены на актуальные trixie-варианты тех же
  поддерживаемых мажоров (`node:22-trixie-slim`, `golang:1.26-trixie`).
- Версии Go/Node-зависимостей и `go.mod` не менялись; lock-файлы сохранены.

## Результаты сканирования до/после

| Показатель | До (bookworm) | После (trixie) |
| --- | ---: | ---: |
| Записей «пакет-уязвимость» | 3335 | 1274 |
| Уникальных CVE | 721 | 445 |
| CRITICAL (уникальных) | 10 | 3 |
| HIGH (уникальных) | 102 | 41 |
| MEDIUM (уникальных) | 313 | 180 |
| LOW (уникальных) | 199 | 126 |
| UNKNOWN (уникальных) | 97 | 95 |
| С фиксированной версией в Debian | 0 | 0 |

В baseline все находки были неисправленными версиями bookworm. В trixie устранены
7 из 10 критических CVE (проверено по Debian Security Tracker):

- `CVE-2026-135736` (ffmpeg `vf_deband`, heap OOB) — исправлена в trixie-security
  `7:7.1.6-0+deb13u1`, DSA;
- `CVE-2023-6879` (libaom AV1 heap overflow) — исправлена в `3.12.1-1+deb13u1`;
- `CVE-2025-47917`, `CVE-2026-34873`, `CVE-2026-34875` (mbedTLS) — исправлены в
  trixie `3.6.6-0.1~deb13u1`;
- `CVE-2026-58016` (glib D-Bus introspection) — исправлена в `2.84.4-3~deb13u5`;
- `CVE-2023-45853` (zlib/minizip) — исправлена в trixie `1:1.3.dfsg+really1.3.1-1+deb13u1`.

Для ffmpeg на каждый из 8 `libav*/libsw*` пакетов было 294 CVE (1 CRITICAL, 47 HIGH),
в trixie осталось 78 (0 CRITICAL, 0 HIGH: только MEDIUM/LOW/UNKNOWN). В Go-бинарнике
`usr/local/bin/runeamp` уязвимостей нет: Go 1.26.12 и модули `modernc.org/sqlite`
1.63.0, `golang.org/x/sys` 0.49.0 и др. проверены Trivy (включая `gobinary`).

## Оставшиеся находки и обоснованные исключения

Все 3 CRITICAL и 41 HIGH в итоговом образе сверены 30.12.2026 с официальными
страницами Debian Security Tracker (`https://security-tracker.debian.org/tracker/<CVE>`):
Debian trixie помечает установленные версии как `vulnerable`, исправленной версии в
trixie на дату аудита нет (для части CVE исправление есть только в forky/sid).
Они перечислены в `.trivyignore.yaml` с обоснованием и сроком пересмотра
`2027-06-30`; при появлении исправления в Debian запись нужно удалить, пересобрать
образ и пересканировать.

Группы исключений и оценка достижимости:

| Пакеты | CVE | Почему не достигается в RuneAmp |
| --- | --- | --- |
| libxml2 (7) | [CVE-2026-6653](https://security-tracker.debian.org/tracker/CVE-2026-6653), [CVE-2026-74860](https://security-tracker.debian.org/tracker/CVE-2026-74860), [CVE-2026-86138](https://security-tracker.debian.org/tracker/CVE-2026-86138), [CVE-2026-86140](https://security-tracker.debian.org/tracker/CVE-2026-86140), [CVE-2026-86142](https://security-tracker.debian.org/tracker/CVE-2026-86142), [CVE-2026-86143](https://security-tracker.debian.org/tracker/CVE-2026-86143), [CVE-2026-86144](https://security-tracker.debian.org/tracker/CVE-2026-86144) | XML-пути ffmpeg/libarchive (DASH/XAR и т.п.) в RuneAmp не включены: ffmpeg вызывается с фиксированным audio demuxer и `-protocol_whitelist file,pipe`, reader поддерживает только tar/zip/rar/7z/gzip/bzip2/xz/zstd/raw (без XAR); Python bindings не установлены. Остаточный риск принят до фикса Debian. |
| libsqlite3-0 (6) | [CVE-2026-119373](https://security-tracker.debian.org/tracker/CVE-2026-119373), [CVE-2026-119374](https://security-tracker.debian.org/tracker/CVE-2026-119374), [CVE-2026-119379](https://security-tracker.debian.org/tracker/CVE-2026-119379), [CVE-2026-119586](https://security-tracker.debian.org/tracker/CVE-2026-119586), [CVE-2026-154739](https://security-tracker.debian.org/tracker/CVE-2026-154739), [CVE-2026-154740](https://security-tracker.debian.org/tracker/CVE-2026-154740) | RuneAmp использует pure-Go `modernc.org/sqlite`; `libsqlite3-0` не линкуется приложением/ffmpeg, а только неиспользуемой base-библиотекой `liblastlog2`; CLI `sqlite3` не установлен. |
| libcjson1 (5), libexpat1 (5) | [CVE-2026-16554](https://security-tracker.debian.org/tracker/CVE-2026-16554), [CVE-2026-29036](https://security-tracker.debian.org/tracker/CVE-2026-29036), [CVE-2026-67215](https://security-tracker.debian.org/tracker/CVE-2026-67215), [CVE-2026-67216](https://security-tracker.debian.org/tracker/CVE-2026-67216), [CVE-2026-87933](https://security-tracker.debian.org/tracker/CVE-2026-87933); [CVE-2026-113351](https://security-tracker.debian.org/tracker/CVE-2026-113351), [CVE-2026-115506](https://security-tracker.debian.org/tracker/CVE-2026-115506), [CVE-2026-117610](https://security-tracker.debian.org/tracker/CVE-2026-117610), [CVE-2026-118370](https://security-tracker.debian.org/tracker/CVE-2026-118370), [CVE-2026-137992](https://security-tracker.debian.org/tracker/CVE-2026-137992) | JSON в приложении обрабатывается `encoding/json`, cJSON не вызывается; XML-входа у приложения нет, expat задействуется только в неиспользуемых XML-ветках ffmpeg/libarchive. |
| libmbedcrypto16 (2) | [CVE-2026-115490](https://security-tracker.debian.org/tracker/CVE-2026-115490), [CVE-2026-116375](https://security-tracker.debian.org/tracker/CVE-2026-116375) | TLS-клиент mbedTLS не используется: HTTPS/сессии RuneAmp работают через Go `crypto/tls`, а ffmpeg ограничен локальным fd и протоколами `file,pipe`. |
| util-linux/bsdutils/libblkid/libmount/login/liblastlog2/libuuid/libsmartcols (10 пакетов, 4 CVE), dpkg, perl-base, libsystemd0, libncursesw6, libtiff6, libacl1 | [CVE-2026-76642](https://security-tracker.debian.org/tracker/CVE-2026-76642), [CVE-2026-78408](https://security-tracker.debian.org/tracker/CVE-2026-78408), [CVE-2026-78409](https://security-tracker.debian.org/tracker/CVE-2026-78409), [CVE-2026-78410](https://security-tracker.debian.org/tracker/CVE-2026-78410), [CVE-2026-91094](https://security-tracker.debian.org/tracker/CVE-2026-91094), [CVE-2026-9538](https://security-tracker.debian.org/tracker/CVE-2026-9538), [CVE-2026-16742](https://security-tracker.debian.org/tracker/CVE-2026-16742), [CVE-2025-69720](https://security-tracker.debian.org/tracker/CVE-2025-69720), [CVE-2026-52490](https://security-tracker.debian.org/tracker/CVE-2026-52490), [CVE-2026-54369](https://security-tracker.debian.org/tracker/CVE-2026-54369) | RuneAmp не вызывает mount/nsenter/dpkg/perl/infocmp/tiffcrop/systemd-homed; tiffcrop и systemd-homed отсутствуют, остальные base-утилиты не обслуживают запросы и недоступны снаружи (entrypoint фиксирован). Контейнер запускает один non-root процесс с `cap_drop: ALL`; reader не пишет файлы на диск (нет pathname-операций libacl). |
| libgssapi-krb5-2/krb5 (3), libsndfile1, glibc | [CVE-2026-137717](https://security-tracker.debian.org/tracker/CVE-2026-137717), [CVE-2026-144713](https://security-tracker.debian.org/tracker/CVE-2026-144713), [CVE-2026-144715](https://security-tracker.debian.org/tracker/CVE-2026-144715), [CVE-2026-37555](https://security-tracker.debian.org/tracker/CVE-2026-37555), [CVE-2026-146838](https://security-tracker.debian.org/tracker/CVE-2026-146838) | KDC/kadmind и Kerberos-аутентификация отсутствуют; libsndfile напрямую не вызывается (ffmpeg использует встроенные декодеры для форматов RuneAmp, вход — локальный fd); статический Go-сервер не использует glibc iconv CP1255. Остаточный риск принят до фикса Debian. |
| libxi6/libx11-6/libxrender1 (4) | [CVE-2026-109089](https://security-tracker.debian.org/tracker/CVE-2026-109089), [CVE-2026-109090](https://security-tracker.debian.org/tracker/CVE-2026-109090), [CVE-2026-88806](https://security-tracker.debian.org/tracker/CVE-2026-88806), [CVE-2026-88807](https://security-tracker.debian.org/tracker/CVE-2026-88807) | Требуется вредоносный X-сервер; контейнер headless, X-сервера и дисплея нет. |

## Проверка в CI

В `.github/workflows/ci.yml` образ собирается один раз, проверяется и только затем
публикуется без повторной сборки:

1. Job `image-scan` (выполняется для PR и push, права только `contents: read`):
   - `docker/metadata-action@v5` с `flavor: latest=auto` формирует: на обычном
     push в `main` — только `sha-*`; на push тега `v*` — semver-версию (например
     `0.16.7`), `latest` и `sha-*`. Обычный push `main` не обновляет `latest`;
   - `docker/build-push-action@v6` собирает образ один раз с `push: false`,
     `load: true`, `pull: true` в локальный Docker daemon (теги metadata плюс
     локальный `runeamp:ci-scan`), кеш — `type=gha`;
   - Trivy v0.77.0 (`aquasecurity/trivy-action@v0.36.0`) сканирует именно
     `runeamp:ci-scan`: шаг 1 падает при любой исправимой уязвимости любого уровня
     (`ignore-unfixed: true`, без ignore-файла, все severity), шаг 2 падает при
     неразобранной HIGH/CRITICAL без записи в `.trivyignore.yaml`;
   - на push (не на PR) после обоих сканов проверяется, что каждый публикуемый тег
     указывает на тот же `image_id`, что и проверенный `runeamp:ci-scan`; отдельно
     проверяются инварианты: `main` публикует только `sha-*` без `latest`, а тег
     `v*` — `latest`, соответствующую semver-версию и `sha-*`. Только затем образ
     экспортируется в `docker save` tar и загружается как artifact на 1 день. На PR
     artifact не создаётся, входа в registry и публикации нет.
2. Job `image` (только `github.event_name == 'push'`, `needs: [test, image-scan]`,
   права `contents: read`, `packages: write`, `concurrency: runeamp-ghcr-publish` с
   `cancel-in-progress: false` — одновременные публикации сериализуются, гонка
   обновления тегов исключена):
   - скачивает artifact, загружает `docker load`, сверяет фактический `image_id` с
     `image_id` проверенного образа из `image-scan`;
   - выполняет `docker login` в GHCR и для каждого тега из metadata-вывода делает
     `docker tag` + `docker push` уже проверенного образа (никакой сборки,
     `build-push-action` с `push: true` в workflow отсутствует); `latest` при
     наличии пушится последним, после semver-тега и `sha-*`, и только для `v*`-тега;
   - при несовпадении ID, отсутствии artifact/тегов, попытке публикации `latest`
     из branch-push или ошибке любого предыдущего шага публикация не выполняется.
     Обходного второго workflow/публикации нет.

На момент аудита 30.12.2026 (до выпуска 0.16.7) `ghcr.io/mirivlad/runeamp:latest`,
`0.16.6` и `sha-0872656` указывали на один digest
`sha256:ed8aaa43457b5e4d53ae416b511fafa99c8de2b4431566ed17a8a27b86afaf94`
(релиз 0.16.6, коммит `0872656`). После каждого релиза проверяется, что digest
`latest` совпадает с digest последнего semver-тега: оба тега пушатся из одного
проверенного `image_id` в tag-workflow, а обычный push `main` `latest` не трогает.
PR #39 не публикует образ и не меняет `latest`/существующие теги. Публикация
GitHub Release workflow не выполняет; push рабочей ветки без PR workflow не запускает.

## Проверки и совместимость

- `go test ./...` — PASS; `npm run build` — PASS; `npm audit` — 0 уязвимостей;
- Docker build с `--pull` проходит для всех стадий (Node/npm, Go, C reader);
- smoke-запуск итогового контейнера с `read_only`, `tmpfs /tmp`, `cap_drop: ALL`,
  `no-new-privileges`, UID 10001: HTTP `/` и `/api/formats` отвечают, `ffmpeg` 7.1.6
  и `ffprobe` доступны, `runeamp-archive-reader` читает zip/tar-архивы, libarchive
  загружает нужные `libav*/libarchive` зависимости;
- данные и тома (`/data`, `/uploads`, `/music`) и формат SQLite не менялись;
  production-контейнеры не перезапускались и не обновлялись.

## Ограничения и пересмотр

- CI блокирует исправимые находки и неразобранные HIGH/CRITICAL; неисправимые
  MEDIUM/LOW/UNKNOWN остаются в отчёте Trivy и не ломают CI (их сотни в base
  Debian/ffmpeg). При обновлении базы Trivy новые HIGH/CRITICAL потребуют проверки
  и либо исправления, либо обоснованной записи в `.trivyignore.yaml`.
- Исключения действуют до `2027-06-30`; пересматривать их следует при каждом
  обновлении базовых образов, появлении DSA/fixed version в trixie и не реже раза в
  полгода. Для CVE с исправлением в forky/sid фикса в trixie ожидается от Debian.
- Проверка достижимости основана на анализе кода вызовов (`cmd/runeamp/audio_audit.go`,
  `cmd/runeamp/main.go`, `third_party/archive/read.c`), конфигурации контейнера и
  ограничений протоколов/форматов; она не заменяет изоляцию контейнера.
