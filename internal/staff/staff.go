package staff

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/mail"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"golang.org/x/crypto/bcrypt"
)

const (
	sessionLifetime = 12 * time.Hour
	loginCSRFMaxAge = 10 * time.Minute
	passwordCost    = 12
	tokenBytes      = 32
	// Bcrypt of a public, deliberately unusable value for timing parity when
	// the email doesn't identify a staff account.
	dummyPasswordHash = "$2y$12$cgQqvFFh1DtIK1MWYh6fFu.UK/MAaJtZViPZZzo4lQKnDiTZedmii"
)

var (
	errCredentials = errors.New("invalid staff credentials")
	errThrottled   = errors.New("sign-in throttled")
	errBusy        = errors.New("sign-in capacity exhausted")
)

type Service struct {
	pool        *pgxpool.Pool
	queries     *dbsql.Queries
	secure      bool
	logger      *slog.Logger
	verifySlots chan struct{}
}

func New(pool *pgxpool.Pool, secure bool, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{pool: pool, queries: dbsql.New(pool), secure: secure, logger: logger, verifySlots: make(chan struct{}, 4)}
}

type User struct {
	ID    int64  `json:"id,string"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

func (s *Service) Create(ctx context.Context, email, name string, password []byte) error {
	email = normalizeEmail(email)
	if !validEmail(email) {
		return errors.New("enter a valid staff email (up to 255 bytes)")
	}
	name = strings.TrimSpace(name)
	if !utf8.ValidString(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 || name == "" || utf8.RuneCountInString(name) > 255 {
		return errors.New("enter a staff name (1–255 characters, no control characters)")
	}
	if !utf8.Valid(password) || utf8.RuneCount(password) < 12 || len(password) > 72 {
		return errors.New("password must be at least 12 characters and at most 72 bytes")
	}
	hash, err := bcrypt.GenerateFromPassword(password, passwordCost)
	if err != nil {
		return errors.New("could not hash password")
	}
	err = s.queries.CreateStaff(ctx, dbsql.CreateStaffParams{Email: email, Name: name, PasswordHash: string(hash)})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return errors.New("a user with this email already exists")
	}
	if err != nil {
		return errors.New("could not create staff user; check PostgreSQL and migrations")
	}
	return nil
}

func normalizeEmail(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

func validEmail(email string) bool {
	if len(email) > 255 || strings.IndexFunc(email, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return false
	}
	addr, err := mail.ParseAddress(email)
	return err == nil && addr.Address == email
}

func loginBucket(key string) []byte {
	hash := sha256.Sum256([]byte(key))
	return hash[:]
}

func (s *Service) signIn(ctx context.Context, ip, email, password, previousToken string) (session, error) {
	select {
	case s.verifySlots <- struct{}{}:
		defer func() { <-s.verifySlots }()
	default:
		return session{}, errBusy
	}
	accountBucket := loginBucket("email\x00" + ip + "\x00" + email)
	for _, bucket := range []dbsql.ConsumeLoginAttemptParams{
		{Bucket: loginBucket("ip\x00" + ip), AttemptLimit: 30},
		{Bucket: accountBucket, AttemptLimit: 5},
	} {
		if _, err := s.queries.ConsumeLoginAttempt(ctx, bucket); errors.Is(err, pgx.ErrNoRows) {
			return session{}, errThrottled
		} else if err != nil {
			return session{}, err
		}
	}
	if err := s.queries.PruneExpiredLoginAttempts(ctx); err != nil {
		return session{}, err
	}
	account, err := s.queries.LoginCandidate(ctx, email)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return session{}, err
	}
	hash := dummyPasswordHash
	if account.IsStaff {
		hash = account.PasswordHash
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil || !account.IsStaff {
		return session{}, errCredentials
	}
	current := session{user: User{ID: account.ID, Email: account.Email, Name: account.Name}, token: newToken()}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if validToken(previousToken) {
			if err := q.RevokeStaffSession(ctx, digest(previousToken)); err != nil {
				return err
			}
		}
		expires, err := q.StartStaffSession(ctx, dbsql.StartStaffSessionParams{
			UserID: account.ID, TokenHash: digest(current.token), TtlSeconds: int32(sessionLifetime / time.Second),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return errCredentials
		}
		if err != nil {
			return err
		}
		current.expires = expires.Time.UTC()
		if err := q.PruneExpiredStaffSessions(ctx); err != nil {
			return err
		}
		return q.ResetLoginAttempts(ctx, accountBucket)
	})
	return current, err
}

func newToken() string {
	var random [tokenBytes]byte
	rand.Read(random[:])
	return base64.RawURLEncoding.EncodeToString(random[:])
}

func validToken(token string) bool {
	if len(token) != base64.RawURLEncoding.EncodedLen(tokenBytes) {
		return false
	}
	var decoded [tokenBytes]byte
	n, err := base64.RawURLEncoding.Strict().Decode(decoded[:], []byte(token))
	return err == nil && n == tokenBytes
}

func digest(token string) []byte {
	hash := sha256.Sum256([]byte(token))
	return hash[:]
}

type session struct {
	user    User
	token   string
	expires time.Time
}

func (s session) csrf() string {
	return base64.RawURLEncoding.EncodeToString(digest("merge-pipeline/csrf/v1\x00" + s.token))
}
