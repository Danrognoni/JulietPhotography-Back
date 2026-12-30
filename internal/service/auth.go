package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/julietamarateo/photography-backend/internal/config"
	"github.com/julietamarateo/photography-backend/internal/model"
	"golang.org/x/crypto/bcrypt"
)

var (
	ErrInvalidCredentials = errors.New("El email o la contraseña son incorrectos.")
	// Precomputed dummy bcrypt hash to keep invalid-email login timing constant (prevents user enumeration).
	dummyBcryptHash, _ = bcrypt.GenerateFromPassword([]byte("constant-time-dummy-secret-value"), bcrypt.DefaultCost)
)

type JWTClaims struct {
	Role string `json:"role"`
	jwt.RegisteredClaims
}

type AuthService struct {
	pool *pgxpool.Pool
	cfg  *config.Config
}

func NewAuthService(pool *pgxpool.Pool, cfg *config.Config) *AuthService {
	return &AuthService{pool: pool, cfg: cfg}
}

// signingMethodForKey matches JJWT Keys.hmacShaKeyFor algorithm selection by byte length.
func signingMethodForKey(key []byte) jwt.SigningMethod {
	switch {
	case len(key) >= 64:
		return jwt.SigningMethodHS512
	case len(key) >= 48:
		return jwt.SigningMethodHS384
	default:
		return jwt.SigningMethodHS256
	}
}

func (s *AuthService) GenerateToken(email, role string) (string, error) {
	if role == "" {
		role = "ROLE_ADMIN"
	}
	if !strings.HasPrefix(role, "ROLE_") {
		role = "ROLE_" + role
	}

	now := time.Now()
	claims := JWTClaims{
		Role: role,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   email,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(s.cfg.JWTExpiration)),
		},
	}

	method := signingMethodForKey(s.cfg.JWTKeyBytes)
	token := jwt.NewWithClaims(method, claims)
	return token.SignedString(s.cfg.JWTKeyBytes)
}

func (s *AuthService) ValidateToken(tokenStr string) (*JWTClaims, error) {
	claims := &JWTClaims{}
	parsed, err := jwt.ParseWithClaims(tokenStr, claims, func(token *jwt.Token) (any, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return s.cfg.JWTKeyBytes, nil
	})
	if err != nil || !parsed.Valid {
		return nil, errors.New("invalid jwt token")
	}

	if strings.TrimSpace(claims.Role) == "" {
		claims.Role = "ROLE_ADMIN"
	} else if !strings.HasPrefix(claims.Role, "ROLE_") {
		claims.Role = "ROLE_" + claims.Role
	}
	return claims, nil
}

func (s *AuthService) Login(ctx context.Context, req model.AuthRequest) (*model.AuthResponse, error) {
	cleanEmail := strings.ToLower(strings.TrimSpace(req.Email))
	if cleanEmail == "" || strings.TrimSpace(req.Password) == "" {
		_ = bcrypt.CompareHashAndPassword(dummyBcryptHash, []byte(req.Password))
		return nil, ErrInvalidCredentials
	}
	if cleanEmail != s.cfg.AdminEmail {
		_ = bcrypt.CompareHashAndPassword(dummyBcryptHash, []byte(req.Password))
		return nil, ErrInvalidCredentials
	}

	var id int64
	var email, hash, role string
	err := s.pool.QueryRow(ctx,
		`SELECT id, email, password, role FROM users WHERE LOWER(email) = $1 LIMIT 1`,
		cleanEmail,
	).Scan(&id, &email, &hash, &role)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			_ = bcrypt.CompareHashAndPassword(dummyBcryptHash, []byte(req.Password))
			return nil, ErrInvalidCredentials
		}
		return nil, err
	}

	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)); err != nil {
		return nil, ErrInvalidCredentials
	}

	token, err := s.GenerateToken(email, role)
	if err != nil {
		return nil, err
	}

	return &model.AuthResponse{
		Token: token,
		Type:  "Bearer",
		Email: email,
		Role:  role,
	}, nil
}

func (s *AuthService) GetUserByEmail(ctx context.Context, email string) (*model.MeResponse, error) {
	var me model.MeResponse
	err := s.pool.QueryRow(ctx,
		`SELECT id, email, role FROM users WHERE LOWER(email) = LOWER($1) LIMIT 1`,
		email,
	).Scan(&me.ID, &me.Email, &me.Role)
	if err != nil {
		return nil, err
	}
	return &me, nil
}
