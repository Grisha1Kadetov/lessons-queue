package store

import (
	"errors"
	"sort"
	"strconv"
	"sync"
	"time"

	"queue/internal/config"
)

type UserID = int64

type Person struct {
	Name  string
	User  *User // заполнится после регистрации
}

type User struct {
	TGID    UserID
	Name    string // имя из справочника people
	Created time.Time
	// Заявки: одна запись на препода = одна заявка.
	Requests map[string]*Request // key=Teacher
}

type Request struct {
	Subject string
	Teacher string
	Active  bool // пользователь хочет идти к этому преподавателю
}

type Session struct {
	Teacher   string
	UserID    UserID
	StartedAt time.Time
	Until     time.Time
}

type Pending struct {
	Teacher   string
	UserID    UserID
	ExpireAt  time.Time
}

type LessonState string

const (
	LessonStopped LessonState = "stopped"
	LessonRunning LessonState = "running"
)

type Store struct {
	mu sync.Mutex

	cfg *config.Config

	// Справочник допустимых персон
	persons map[string]*Person // name->person

	// Зарегистрированные пользователи
	users map[UserID]*User

	// Админы (по username или ID строкой)
	admins map[string]struct{}

	// Текущее состояние урока
	lessonState LessonState

	// Блокировка преподавателей: занято ли сейчас
	teacherBusy map[string]bool

	// Текущие сессии: teacher->Session
	sessions map[string]*Session

	// Ожидающие подтверждения: user->Pending
	pending map[UserID]*Pending

	// Пройден ли пользователь в текущем цикле
	visitedInCycle map[UserID]bool

	// Порядок обхода – фиксированный список зарегистрированных пользователей
	order []UserID
}

func NewInMemoryStore(cfg *config.Config) *Store {
	s := &Store{
		cfg:           cfg,
		persons:       make(map[string]*Person),
		users:         make(map[UserID]*User),
		admins:        make(map[string]struct{}),
		lessonState:   LessonStopped,
		teacherBusy:   make(map[string]bool),
		sessions:      make(map[string]*Session),
		pending:       make(map[UserID]*Pending),
		visitedInCycle: make(map[UserID]bool),
	}
	for _, p := range cfg.People {
		s.persons[p] = &Person{Name: p}
	}
	for _, a := range cfg.Admins {
		s.admins[a] = struct{}{}
	}
	for _, t := range cfg.Lesson.Teachers {
		s.teacherBusy[t] = false
	}
	return s
}

func (s *Store) IsAdmin(username string, id int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.admins[username]; ok && username != "" {
		return true
	}
	if _, ok := s.admins[strconv.FormatInt(id, 10)]; ok {
		return true
	}
	return false
}

func (s *Store) RegisterUser(tgid UserID, personName string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.persons[personName]
	if !ok {
		return errors.New("person not in whitelist")
	}
	if p.User != nil && p.User.TGID != tgid {
		return errors.New("this person is already bound to another Telegram account")
	}
	if p.User == nil {
		u := &User{TGID: tgid, Name: personName, Created: time.Now(), Requests: map[string]*Request{}}
		p.User = u
		s.users[tgid] = u
		// обновим порядок обхода
		s.recomputeOrder()
	}
	return nil
}

func (s *Store) recomputeOrder() {
	ids := make([]UserID, 0, len(s.users))
	for id := range s.users {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	s.order = ids
}

func (s *Store) AddOrToggleRequest(uid UserID, teacher string, active bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[uid]
	if !ok { return errors.New("user not registered") }
	u.Requests[teacher] = &Request{Subject: s.cfg.Lesson.Subject, Teacher: teacher, Active: active}
	return nil
}

// RemoveRequest удаляет заявку пользователя к конкретному преподавателю.
func (s *Store) RemoveRequest(uid UserID, teacher string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	u, ok := s.users[uid]
	if !ok || u == nil {
		return
	}
	if u.Requests == nil {
		return
	}
	delete(u.Requests, teacher)
}

func (s *Store) GetConfig() *config.Config { return s.cfg }

func (s *Store) StartLesson() { s.mu.Lock(); s.lessonState = LessonRunning; s.visitedInCycle = map[UserID]bool{}; s.mu.Unlock() }
func (s *Store) StopLesson()  { s.mu.Lock(); s.lessonState = LessonStopped; s.pending = map[UserID]*Pending{}; s.sessions = map[string]*Session{}; for t := range s.teacherBusy { s.teacherBusy[t] = false }; s.mu.Unlock() }
func (s *Store) LessonState() LessonState { s.mu.Lock(); defer s.mu.Unlock(); return s.lessonState }

func (s *Store) NextCycleIfNeeded() {
	s.mu.Lock(); defer s.mu.Unlock()
	// Если все зарегистрированные посетили, обнуляем флаги и начинаем заново
	if len(s.order) == 0 { return }
	for _, id := range s.order {
		if !s.visitedInCycle[id] {
			return
		}
	}
	s.visitedInCycle = map[UserID]bool{}
}

// Итерация по порядку; возвращает копию snapshot
func (s *Store) SnapshotOrder() []UserID {
	s.mu.Lock(); defer s.mu.Unlock()
	cp := make([]UserID, len(s.order))
	copy(cp, s.order)
	return cp
}

func (s *Store) UserSnapshot(id UserID) *User {
	s.mu.Lock(); defer s.mu.Unlock()
	u := s.users[id]
	if u == nil { return nil }
	// лёгкая копия для чтения
	cp := *u
	cp.Requests = map[string]*Request{}
	for k, v := range u.Requests {
		vv := *v
		cp.Requests[k] = &vv
	}
	return &cp
}

func (s *Store) Teachers() []string { s.mu.Lock(); defer s.mu.Unlock(); return append([]string{}, s.cfg.Lesson.Teachers...) }

func (s *Store) IsTeacherFree(t string) bool { s.mu.Lock(); defer s.mu.Unlock(); return !s.teacherBusy[t] }

func (s *Store) SetTeacherBusy(t string, busy bool) { s.mu.Lock(); s.teacherBusy[t] = busy; s.mu.Unlock() }

func (s *Store) SetPending(uid UserID, teacher string, until time.Time) { s.mu.Lock(); s.pending[uid] = &Pending{Teacher: teacher, UserID: uid, ExpireAt: until}; s.mu.Unlock() }
func (s *Store) GetPending(uid UserID) *Pending { s.mu.Lock(); defer s.mu.Unlock(); return s.pending[uid] }
func (s *Store) ClearPending(uid UserID) { s.mu.Lock(); delete(s.pending, uid); s.mu.Unlock() }

func (s *Store) StartSession(teacher string, uid UserID, until time.Time) {
	s.mu.Lock()
	s.sessions[teacher] = &Session{Teacher: teacher, UserID: uid, StartedAt: time.Now(), Until: until}
	s.teacherBusy[teacher] = true
	s.visitedInCycle[uid] = true
	s.mu.Unlock()
}

func (s *Store) EndSession(teacher string) (uid UserID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess, ok := s.sessions[teacher]; ok {
		uid = sess.UserID
	}
	delete(s.sessions, teacher)
	s.teacherBusy[teacher] = false
	return
}

func (s *Store) SessionOf(teacher string) *Session { s.mu.Lock(); defer s.mu.Unlock(); return s.sessions[teacher] }

func (s *Store) HasVisitedInCycle(uid UserID) bool { s.mu.Lock(); defer s.mu.Unlock(); return s.visitedInCycle[uid] }
