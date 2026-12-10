# hotel-booking

Сайт/приложение для поиска и бронирования номеров в сети отелей.
В качестве БД используется PostgreSQL, в качестве протокола клиент-серверного взаимодействия - REST, сервер написан на Go.

Автор: Завьялов Богдан

## Использованные требования

Функциональные требования:
- Пользователь может найти отель по названию, городу, оценкам, наличию номеров в указанные даты, цене самого дешёвого номера.
- Пользователь может изучить карточку отеля: название, адрес, существующие виды номеров.
- Пользователь может посмотреть, сколько и какие виды номеров доступны в отеле на указанную дату, и стоимость номера определённого вида на эту дату. Стоимость номера меняется раз в день и не чаще.
- Пользователь может забронировать номер на сайте. Одна бронь может включать один или несколько номеров. Оплата наличными по прибытии.
- Пользователь может просмотреть свои брони и отменить бронь.
- Нельзя принять новую бронь, если этот вид номеров закончился в отеле на эти даты.
- (Опционально) Поиск номеров определённого вида на определённую дату среди всех отелей.

Нефункциональные требования:
- чтение будет чаще записи, нужна большая пропускная способность на чтение;
- приоритет отдаём скорости поиска и консистентности при бронировании (нельзя забронировать одно место дважды).

## Выделенные сущности системы

- User - пользователь
- Hotel - отель
- RoomType - вид номера в конкретном отеле
- RoomTypeDay - цена и число свободных номеров вида на конкретный день
- Review - оценка отеля
- Booking - бронь
- BookingItem - позиция брони (вид номера и количество)

## Схема зависимостей в БД

```mermaid
erDiagram
    users ||--o{ bookings : makes
    users ||--o{ reviews : writes
    hotels ||--o{ room_types : has
    hotels ||--o{ reviews : receives
    room_types ||--o{ room_type_days : "price and availability per day"
    bookings ||--|{ booking_items : contains
    room_types ||--o{ booking_items : "booked as"
```

| Таблица | Назначение |
|---|---|
| `users` | пользователи (имя, email, телефон) |
| `hotels` | отели (название, город, адрес, описание) |
| `room_types` | виды номеров отеля, вместимость и общее число номеров |
| `room_type_days` | цена и число свободных номеров вида на каждый день, PK `(room_type_id, day)` |
| `reviews` | оценки отелей (1-5) |
| `bookings` | брони (даты, статус `active`/`cancelled`) |
| `booking_items` | состав брони: вид номера, количество, итоговая цена |

Типы: идентификаторы `BIGINT GENERATED ALWAYS AS IDENTITY`, текст `TEXT`, даты `DATE`, время создания `TIMESTAMPTZ`, цены `NUMERIC(10,2)` (не `float`, чтобы не копились ошибки округления), оценка `SMALLINT` с `CHECK (1..5)`.
Индексы: `hotels(lower(city))`, `hotels(lower(name))`, GIN `pg_trgm` для нечёткого поиска по `lower(name)` и `lower(city)`, `room_type_days(day)`, `reviews(hotel_id)`, `bookings(user_id)`.

### Как обеспечена консистентность бронирования

Бронь создаётся в одной транзакции. Для каждой позиции выполняется

```sql
UPDATE room_type_days SET available_count = available_count - N
WHERE room_type_id = ... AND day >= check_in AND day < check_out AND available_count >= N
```

Если изменилось меньше строк, чем ночей, значит, на какую-то ночь номеров не хватило: транзакция откатывается, клиент получает `409`. Строки блокируются на время транзакции, поэтому две конкурентные брони на последний номер не пройдут обе. `CHECK (available_count >= 0)` дополнительно страхует от ухода в минус. Отмена брони возвращает номера в продажу в той же транзакции.

## Причины наличия избыточности и нарушения нормальных форм

Избыточность:
- `booking_items.total_price` дублирует данные о ценах из `room_type_days`: цены потом могут измениться, а цена оформленной брони должна остаться прежней. Это исторический снимок.
- `room_type_days.available_count` можно было бы вычислить из `room_types.total_count` и броней. Он хранится явно ради скорости поиска и простой атомарной проверки наличия.

Прочее:
- `hotels.city` хранится строкой: у города нет других атрибутов, а отдельная таблица добавила бы `JOIN` в самый частый запрос поиска.
- Средняя оценка отеля не хранится, а считается из `reviews`, чтобы не дублировать данные. Если поиск по оценкам станет узким местом, можно добавить `hotels.avg_rating` и обновлять его триггером.

Остальные таблицы находятся в 3НФ.

## REST API

Формат: JSON, даты `YYYY-MM-DD`. Ошибки: `{"error": "описание"}`.
Коды: `400` - неверный формат запроса, `404` - запись не найдена, `409` - конфликт (нет свободных номеров, дубликат, на запись есть ссылки), `500` - прочие ошибки.

Реализовано (CRUD):

```
POST   /users                       -> User     { "name", "email", "phone"? }
GET    /users/{id}                  -> User
PATCH  /users/{id}                  -> User     { любые из "name", "email", "phone" }
DELETE /users/{id}                  -> 204
GET    /users/{id}/bookings         -> Booking[]

POST   /hotels                      -> Hotel    { "name", "city", "address", "description"? }
GET    /hotels/{id}                 -> Hotel (карточка: name, city, address, description, avg_rating, room_types[])
PATCH  /hotels/{id}                 -> Hotel    { любые из "name", "city", "address", "description" }
DELETE /hotels/{id}                 -> 204
GET    /hotels?name=&city=&min_rating=&max_rating=&max_price= -> Hotel[] (поиск)

POST   /room-types                  -> RoomType { "hotel_id", "name", "capacity", "total_count", "description"? }
GET    /room-types/{id}             -> RoomType
PATCH  /room-types/{id}             -> RoomType { любые из "name", "description", "capacity", "total_count" }
DELETE /room-types/{id}             -> 204

POST   /room-type-days              -> RoomTypeDay { "room_type_id", "day", "price", "available_count" }
GET    /room-type-days/{room_type_id}/{day}   -> RoomTypeDay
PATCH  /room-type-days/{room_type_id}/{day}   -> RoomTypeDay { любые из "price", "available_count" }
DELETE /room-type-days/{room_type_id}/{day}   -> 204

POST   /reviews                     -> Review   { "hotel_id", "user_id", "rating" (1-5), "text"? }
GET    /reviews/{id}                -> Review
PATCH  /reviews/{id}                -> Review   { любые из "rating", "text" }
DELETE /reviews/{id}                -> 204

POST   /bookings                    -> Booking  { "user_id", "check_in", "check_out", "items": [{ "room_type_id", "quantity" }] }
GET    /bookings/{id}               -> Booking
PATCH  /bookings/{id}               -> Booking  { "status": "cancelled" }   (отмена, номера возвращаются в продажу)
DELETE /bookings/{id}               -> 204      (удаляет бронь; активная сначала возвращает номера)

GET    /health                      -> {"status": "ok"}
```

Ночи брони: от `check_in` включительно до `check_out` не включая. Если на какую-то ночь номеров не хватает, возвращается `409` и ничего не бронируется.

`Booking`: `{"id", "user_id", "check_in", "check_out", "status": "active|cancelled", "created_at", "items": [{"room_type_id", "quantity", "total_price"}], "total_price"}`

Спроектировано, пока не реализовано:

```
GET /hotels/{id}/availability?check_in=&check_out=                    -> [{room_type_id, available, price}]
GET /room-types/search?name=&check_in=&check_out=                     -> RoomType[]          (опционально)
```

### Поиск отелей

`GET /hotels` принимает любое сочетание параметров `name`, `city`, `min_rating`, `max_rating` и `max_price`. Название и город ищутся нечётко через PostgreSQL `pg_trgm` (порог сходства по умолчанию — 0.3); границы рейтинга включительные и применяются к средней оценке отеля. `max_price` — максимальная цена за день: отель возвращается, если минимальный дневной тариф среди заведённых `room_type_days` не превышает этот предел. Даты и фактическая доступность пока не учитываются; тариф возвращается в поле `cheapest_price_per_day`. Неверные, повторные и неизвестные query-параметры дают `400`.

### Redis: Cache-Aside

Кэшируются результаты `GET /hotels` отдельно для каждого набора фильтров: это частый read-запрос, тогда как изменения отелей, отзывов и тарифов происходят реже. При промахе запрос выполняется в PostgreSQL, результат помещается в Redis на 30 секунд. После изменения отеля, отзыва, вида номера или дневного тарифа увеличивается версия кэша; старые ключи перестают использоваться и удаляются по TTL. При временной недоступности Redis после запуска поиск продолжает работать через PostgreSQL, а ошибка кэша записывается в лог. `INCR` атомарен, здесь нет составной операции чтения-и-записи, поэтому Redis-транзакция и `WATCH` не требуются.

## Для запуска проекта нужно

Нужны Go 1.22+, PostgreSQL и Redis. Для разработки обе БД можно поднять в Docker: `docker compose up -d`.

1. Скачать зависимости: `go mod tidy`.
2. Применить миграции на свою локальную БД. Либо через make (в Makefile поменять `DATABASE` на путь к вашей БД, затем `make dbu`), либо напрямую:

   ```
   go run ./cmd/api migrate -db-dsn="postgres://user:password@localhost:5432/dbname?sslmode=disable"
   ```

3. Запустить сервер (по умолчанию порт `:8080`, меняется флагом `-addr`):

   ```
   go run ./cmd/api serve -db-dsn="postgres://user:password@localhost:5432/dbname?sslmode=disable"
   ```

Для другого адреса Redis используйте флаг `-redis-url` или переменную окружения `REDIS_URL` (по умолчанию `redis://localhost:6379/0`). Вместо флага `-db-dsn` можно задать переменную окружения `DATABASE_URL`. Проверка: `curl localhost:8080/health`.

Пример сценария:

```
curl -X POST localhost:8080/users  -d '{"name":"Anna","email":"anna@example.com"}'
curl -X POST localhost:8080/hotels -d '{"name":"Grand","city":"Moscow","address":"Tverskaya 1"}'
curl -X POST localhost:8080/room-types -d '{"hotel_id":1,"name":"Standard","capacity":2,"total_count":10}'
curl -X POST localhost:8080/room-type-days -d '{"room_type_id":1,"day":"2026-12-01","price":5000,"available_count":10}'
curl -X POST localhost:8080/room-type-days -d '{"room_type_id":1,"day":"2026-12-02","price":5200,"available_count":10}'
curl -X POST localhost:8080/bookings -d '{"user_id":1,"check_in":"2026-12-01","check_out":"2026-12-03","items":[{"room_type_id":1,"quantity":2}]}'
curl localhost:8080/users/1/bookings
curl -X PATCH localhost:8080/bookings/1 -d '{"status":"cancelled"}'
```
