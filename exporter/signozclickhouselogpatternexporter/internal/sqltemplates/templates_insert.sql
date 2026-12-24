INSERT INTO {{ident .Database}}.{{ident .TableName}} (
    ts_bucket_start,
    pattern_id,
    template
) VALUES (
    ?,
    ?,
    ?
)
