# clickhouse-data-clone

Утилита для копирования базы данных (или набора таблиц) из одного ClickHouse в другой.

Поддерживает:

- копирование всех таблиц БД или выборочно (`only` / `skip`);
- пересоздание таблиц на приёмнике по DDL источника (`recreate`);
- очистку таблиц перед копированием (`truncate`);
- фильтрацию строк по таблицам (`filters`);
- подключение по нативному протоколу (`host:port`, `tcp://`, `tls://`) и по HTTP(S);
- работу через HTTP API ClickHouse, если приёмник (и источник) доступны по `http://` / `https://`;
- продолжение копирования при ошибке отдельной таблицы (`force`).

## Быстрый старт

1. Создайте `config.yaml` рядом с примером `config.yaml.example`:

```sh
cp config.yaml.example config.yaml
```

2. Заполните параметры подключения и базу данных.

3. Запустите копирование:

```sh
go run ./cmd/data-clone run
```

Конфигурация читается из файла `config.yaml` в рабочей директории.

Сборка бинарника:

```sh
go build -o ./dist/bin/data-clone ./cmd/data-clone
./dist/bin/data-clone run
```

Docker:

```sh
docker build -t clickhouse-data-clone .
docker run --rm -v "$PWD/config.yaml:/app/config.yaml" clickhouse-data-clone
```

## Конфигурация

Пример `config.yaml`:

```yaml
source:
  name: analytics
  user: source_user
  password: source_password
  host: https://source-clickhouse.example.com:443

destination:
  name: analytics
  user: destination_user
  password: destination_password
  host: https://destination-clickhouse.example.com:443

recreate: true
truncate: false

tables:
  force: false
  only:
    - table_a
    - table_b
  skip:
    - table_c
  filters:
    events_auth: "event_date >= '2026-01-01'"
```

### `source` и `destination`

Параметры подключения к исходной БД и БД-приёмнику:

| Параметр   | Описание                                                                 |
|------------|--------------------------------------------------------------------------|
| `name`     | Имя базы данных. Должно существовать на соответствующем сервере.         |
| `user`     | Имя пользователя ClickHouse.                                             |
| `password` | Пароль пользователя.                                                     |
| `host`     | Адрес сервера в формате `host:port` или URL со схемой.                    |

Поддерживаемые схемы в `host`:

| Значение `host`                   | Протокол                                      |
|-----------------------------------|-----------------------------------------------|
| `host:9000`                       | Нативный протокол без TLS                     |
| `tcp://host:9000`                 | Нативный протокол без TLS                     |
| `tls://host:9440`, `tcps://...`, `secure://...` | Нативный протокол с TLS            |
| `http://host:8123`                | HTTP API ClickHouse                           |
| `https://host:443`                | HTTP API ClickHouse с TLS                     |

Если `destination.host` задан со схемой `http://` или `https://`, копирование данных
идёт через HTTP(S)-интерфейс ClickHouse. В этом случае `source.host` также должен
быть `http://` или `https://`.

В значениях конфига поддерживается подстановка переменных окружения:

```yaml
source:
  host: ${CH_SOURCE_HOST}
  user: ${CH_SOURCE_USER}
  password: ${CH_SOURCE_PASSWORD}
```

### Общие параметры копирования

| Параметр   | Тип  | По умолчанию | Описание |
|------------|------|--------------|----------|
| `recreate` | bool | `false`      | Перед копированием выполнить на приёмнике `DROP TABLE IF EXISTS` и создать таблицу заново по DDL источника (`SHOW CREATE TABLE`). Для представлений (VIEW) и FOREIGN TABLE тоже пересоздаётся DDL, но данные копируются только из `BASE TABLE`. |
| `truncate` | bool | `false`      | Перед копированием выполнить `TRUNCATE TABLE` на приёмнике. Применяется только к `BASE TABLE`. |

> `recreate: true` удаляет существующие таблицы в базе-приёмнике. Используйте с осторожностью.

### Секция `tables`

| Параметр | Тип             | По умолчанию | Описание |
|----------|-----------------|--------------|----------|
| `only`   | список строк    | пусто        | Если список не пуст, копируются только перечисленные таблицы. Остальные пропускаются. |
| `skip`   | список строк    | пусто        | Таблицы, которые нужно пропустить. |
| `filters`| map `table: WHERE` | пусто     | Для указанных таблиц копируются только строки, удовлетворяющие условию `WHERE`. Условие подставляется в SQL как есть, поэтому должно быть валидным SQL-выражением ClickHouse. |
| `force`  | bool            | `false`      | Если `true`, ошибка вставки данных в таблицу логируется, и утилита продолжает работу со следующей таблицей. Если `false`, копирование останавливается с ошибкой. |

Пример фильтра:

```yaml
tables:
  filters:
    table_a: "created_at >= now() - INTERVAL 7 DAY"
```

Фильтр применяется только к копированию данных. DDL таблицы при `recreate: true` создаётся без изменений.

## Как копируются данные

### Приёмник по HTTP(S)

Используется потоковая передача строк из источника в формате `JSONEachRow`:

1. Утилита выполняет `SELECT * FROM source_db.table [WHERE ...] FORMAT JSONEachRow` через HTTP(S) источника.
2. Строки буферизуются в пакеты и отправляются на приёмник запросами `INSERT INTO destination_db.table FORMAT JSONEachRow`.
3. Если прокси перед приёмником отвечает `413 Payload Too Large`, пакет автоматически делится пополам и отправляется частями, а размер последующих пакетов уменьшается.

Формат `JSONEachRow` обрабатывается самим ClickHouse, поэтому корректно переносятся типы, которые не умеет декодировать Go-драйвер (например, `AggregateFunction`).

### Приёмник по нативному протоколу

Данные копируются запросом на источнике:

```sql
INSERT INTO FUNCTION remote(
    'destination_host',
    'destination_db.table',
    'destination_user',
    'destination_password'
)
SELECT * FROM source_db.table
```

При заданном фильтре добавляется `WHERE <filter>`.

В этом случае источник должен иметь сетевую возможность подключиться к приёмнику, а между ними должен быть доступен нативный протокол ClickHouse.

## Примечания

- База данных на приёмнике должна существовать заранее: утилита не выполняет `CREATE DATABASE`.
- Копируются только таблицы со статусом `BASE TABLE`; для VIEW и FOREIGN TABLE при `recreate: true` переносится только DDL.
- Пароли и другие чувствительные данные не храните в репозитории: `config.yaml` добавлен в `.gitignore`, используйте переменные окружения.
