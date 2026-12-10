CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE INDEX hotels_name_trgm_idx ON hotels USING GIN (lower(name) gin_trgm_ops);
CREATE INDEX hotels_city_trgm_idx ON hotels USING GIN (lower(city) gin_trgm_ops);
