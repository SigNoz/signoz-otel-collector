INSERT INTO {{ident .Database}}.{{ident .TableName}} (
    from_id,
    to_id,
    timestamp
) VALUES (
    ?,
    ?,
    ?
)
