INSERT INTO {{ident .Database}}.{{ident .TableName}} (
    ts_bucket_start,
    pattern_id,
    resource_fingerprint,
    timestamp,
    log_id
) VALUES (
    ?,
    ?,
    ?,
    ?,
    ?
)
