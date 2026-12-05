-- name: CreateStaff :exec
INSERT INTO app_user (email, name, password_hash, is_staff)
VALUES ($1, $2, $3, true);

-- name: LoginCandidate :one
SELECT id, email, name, password_hash, is_staff
FROM app_user WHERE email = $1;

-- name: StartStaffSession :one
INSERT INTO staff_session (token_hash, user_id, expires_at)
SELECT sqlc.arg(token_hash)::bytea, u.id, statement_timestamp() + make_interval(secs => sqlc.arg(ttl_seconds)::integer)
FROM app_user u WHERE u.id = sqlc.arg(user_id)::bigint AND u.is_staff
RETURNING expires_at;

-- name: CurrentStaffSession :one
SELECT u.id, u.email, u.name, u.is_staff
FROM staff_session s JOIN app_user u ON u.id = s.user_id
WHERE s.token_hash = $1 AND s.expires_at > statement_timestamp();

-- name: RevokeStaffSession :exec
DELETE FROM staff_session WHERE token_hash = $1;

-- name: PruneExpiredStaffSessions :exec
DELETE FROM staff_session WHERE token_hash IN (
    SELECT token_hash FROM staff_session
    WHERE expires_at <= statement_timestamp()
    ORDER BY expires_at LIMIT 32 FOR UPDATE SKIP LOCKED
);

-- name: ConsumeLoginAttempt :one
INSERT INTO staff_login_attempt (bucket, attempts, expires_at)
VALUES (sqlc.arg(bucket), 1, statement_timestamp() + interval '1 minute')
ON CONFLICT (bucket) DO UPDATE SET
    attempts = CASE WHEN staff_login_attempt.expires_at <= statement_timestamp() THEN 1
                    ELSE staff_login_attempt.attempts + 1 END,
    expires_at = CASE WHEN staff_login_attempt.expires_at <= statement_timestamp() THEN EXCLUDED.expires_at
                      ELSE staff_login_attempt.expires_at END
WHERE staff_login_attempt.expires_at <= statement_timestamp()
   OR staff_login_attempt.attempts < sqlc.arg(attempt_limit)::integer
RETURNING attempts;

-- name: ResetLoginAttempts :exec
DELETE FROM staff_login_attempt WHERE bucket = $1;

-- name: PruneExpiredLoginAttempts :exec
DELETE FROM staff_login_attempt WHERE bucket IN (
    SELECT bucket FROM staff_login_attempt
    WHERE expires_at <= statement_timestamp()
    ORDER BY expires_at LIMIT 32 FOR UPDATE SKIP LOCKED
);
