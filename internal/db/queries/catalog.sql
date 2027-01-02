-- name: ModelCatalog :one
SELECT read_at, efforts FROM model_catalog;

-- name: KeepModelCatalog :exec
INSERT INTO model_catalog (read_at, efforts) VALUES (@read_at, @efforts)
ON CONFLICT (singleton) DO UPDATE SET read_at = excluded.read_at, efforts = excluded.efforts;
