-- Схема БД для системы бронирования номеров в сети отелей.

CREATE TABLE users (
    id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name       TEXT        NOT NULL,
    email      TEXT        NOT NULL UNIQUE,
    phone      TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE hotels (
    id          BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name        TEXT        NOT NULL,
    city        TEXT        NOT NULL,
    address     TEXT        NOT NULL,
    description TEXT        NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX hotels_city_idx ON hotels (lower(city));
CREATE INDEX hotels_name_idx ON hotels (lower(name));

-- Вид номера в конкретном отеле (например, "Стандарт двухместный").
CREATE TABLE room_types (
    id          BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    hotel_id    BIGINT NOT NULL REFERENCES hotels (id) ON DELETE CASCADE,
    name        TEXT   NOT NULL,
    description TEXT   NOT NULL DEFAULT '',
    capacity    INT    NOT NULL CHECK (capacity > 0),
    total_count INT    NOT NULL CHECK (total_count > 0),
    UNIQUE (hotel_id, name)
);

-- Цена и количество свободных номеров данного вида на конкретный день.
-- Цена меняется не чаще раза в день, поэтому одна строка = один вид номера + один день.
CREATE TABLE room_type_days (
    room_type_id    BIGINT         NOT NULL REFERENCES room_types (id) ON DELETE CASCADE,
    day             DATE           NOT NULL,
    price           NUMERIC(10, 2) NOT NULL CHECK (price >= 0),
    available_count INT            NOT NULL CHECK (available_count >= 0),
    PRIMARY KEY (room_type_id, day)
);
CREATE INDEX room_type_days_day_idx ON room_type_days (day);

CREATE TABLE reviews (
    id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    hotel_id   BIGINT      NOT NULL REFERENCES hotels (id) ON DELETE CASCADE,
    user_id    BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    rating     SMALLINT    NOT NULL CHECK (rating BETWEEN 1 AND 5),
    text       TEXT        NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX reviews_hotel_idx ON reviews (hotel_id);

CREATE TABLE bookings (
    id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id    BIGINT      NOT NULL REFERENCES users (id),
    check_in   DATE        NOT NULL,
    check_out  DATE        NOT NULL,
    status     TEXT        NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'cancelled')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (check_out > check_in)
);
CREATE INDEX bookings_user_idx ON bookings (user_id);

-- Одна бронь может включать несколько видов номеров (и несколько номеров каждого вида).
CREATE TABLE booking_items (
    id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    booking_id   BIGINT         NOT NULL REFERENCES bookings (id) ON DELETE CASCADE,
    room_type_id BIGINT         NOT NULL REFERENCES room_types (id),
    quantity     INT            NOT NULL CHECK (quantity > 0),
    total_price  NUMERIC(12, 2) NOT NULL CHECK (total_price >= 0),
    UNIQUE (booking_id, room_type_id)
);
