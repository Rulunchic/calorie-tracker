package main

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

const cookieName = "ration_session"

func sessionHash(r *http.Request) []byte {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return nil
	}
	h := sha256.Sum256([]byte(c.Value))
	return h[:]
}

func (a *app) currentUser(r *http.Request) (int64, error) {
	var id int64
	err := a.db.QueryRow("SELECT user_id FROM sessions WHERE hash=? AND expires>unixepoch()", sessionHash(r)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

type account struct {
	Login    string    `json:"login"`
	Settings *Settings `json:"settings"`
}

func (a *app) account(id int64) (account, error) {
	var u account
	var raw sql.NullString
	err := a.db.QueryRow("SELECT coalesce(login,''),settings FROM users WHERE id=?", id).Scan(&u.Login, &raw)
	if err == nil && raw.Valid {
		err = json.Unmarshal([]byte(raw.String), &u.Settings)
	}
	return u, err
}

func setSession(w http.ResponseWriter, r *http.Request, tx *sql.Tx, id int64) error {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return err
	}
	token := hex.EncodeToString(buf[:])
	hash := sha256.Sum256([]byte(token))
	expires := time.Now().Add(30 * 24 * time.Hour)
	if _, err := tx.Exec("DELETE FROM sessions WHERE hash=?", sessionHash(r)); err != nil {
		return err
	}
	if _, err := tx.Exec("INSERT INTO sessions VALUES(?,?,?)", hash[:], id, expires.Unix()); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: token, Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode, Expires: expires})
	return nil
}

func (a *app) session(w http.ResponseWriter, r *http.Request, id int64) (any, error) {
	if id != 0 {
		return a.account(id)
	}
	tx, err := a.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`DELETE FROM sessions WHERE expires<=unixepoch();
        DELETE FROM users WHERE login IS NULL AND NOT EXISTS(SELECT 1 FROM sessions WHERE user_id=users.id)`); err != nil {
		return nil, err
	}
	row, err := tx.Exec("INSERT INTO users DEFAULT VALUES")
	if err != nil {
		return nil, err
	}
	id, err = row.LastInsertId()
	if err != nil {
		return nil, err
	}
	return account{}, setSession(w, r, tx, id)
}

type credentials struct {
	Login    string `json:"login"`
	Password string `json:"password"`
}

func readCredentials(r *http.Request) (credentials, error) {
	var c credentials
	if err := decode(r, &c); err != nil {
		return c, err
	}
	c.Login = strings.ToLower(strings.TrimSpace(c.Login))
	size := utf8.RuneCountInString(c.Login)
	if size < 3 || size > 48 || strings.ContainsAny(c.Login, " \t\r\n") {
		return c, invalid("Введите логин от 3 до 48 символов без пробелов")
	}
	if utf8.RuneCountInString(c.Password) < 8 || len(c.Password) > 72 {
		return c, invalid("Пароль должен содержать минимум 8 символов и занимать до 72 байт")
	}
	return c, nil
}

func (a *app) register(w http.ResponseWriter, r *http.Request, id int64) (any, error) {
	c, err := readCredentials(r)
	if err != nil {
		return nil, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(c.Password), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}
	tx, err := a.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	row, err := tx.Exec("UPDATE OR IGNORE users SET login=?,password=? WHERE id=? AND login IS NULL", c.Login, hash, id)
	if err != nil {
		return nil, err
	}
	if n, _ := row.RowsAffected(); n == 0 {
		return nil, failure{409, "Логин занят или вы уже вошли в аккаунт"}
	}
	if err = setSession(w, r, tx, id); err != nil {
		return nil, err
	}
	return a.account(id)
}

func (a *app) login(w http.ResponseWriter, r *http.Request, _ int64) (any, error) {
	c, err := readCredentials(r)
	if err != nil {
		return nil, err
	}
	var id int64
	var hash []byte
	err = a.db.QueryRow("SELECT id,password FROM users WHERE login=?", c.Login).Scan(&id, &hash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(c.Password)) != nil {
		return nil, failure{403, "Проверьте логин и пароль"}
	}
	tx, err := a.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = setSession(w, r, tx, id); err != nil {
		return nil, err
	}
	return a.account(id)
}

func (a *app) logout(w http.ResponseWriter, r *http.Request, _ int64) (any, error) {
	return a.session(w, r, 0)
}
