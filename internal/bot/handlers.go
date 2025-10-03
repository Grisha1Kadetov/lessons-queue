package bot

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"queue/internal/config"
	"queue/internal/queue"
	"queue/internal/store"
)

type Handlers struct {
	cfg        *config.Config
	st         *store.Store
	dispatcher *queue.Dispatcher
	api        *tgbotapi.BotAPI
}

func NewHandlers(cfg *config.Config, st *store.Store, d *queue.Dispatcher, api *tgbotapi.BotAPI) *Handlers {
	return &Handlers{cfg: cfg, st: st, dispatcher: d, api: api}
}

func (h *Handlers) HandleUpdate(u tgbotapi.Update) error {
	if u.Message != nil {
		return h.onMessage(u.Message)
	}
	if u.CallbackQuery != nil {
		return h.onCallback(u.CallbackQuery)
	}
	return nil
}

func (h *Handlers) onMessage(m *tgbotapi.Message) error {
	if m.IsCommand() {
		switch m.Command() {
		case "start":
			return h.cmdStart(m)
		case "register":
			return h.cmdRegister(m)
		case "add":
			return h.cmdAdd(m)
		case "toggle":
			return h.cmdToggle(m)
		case "lesson_start":
			return h.cmdLessonStart(m)
		case "lesson_stop":
			return h.cmdLessonStop(m)
		case "status":
			return h.cmdStatus(m)
		default:
			return h.reply(m.Chat.ID, "Команды: /register /add /toggle /status (и для админов: /lesson_start /lesson_stop)")
		}
	}
	return nil
}

func (h *Handlers) cmdStart(m *tgbotapi.Message) error {
	return h.reply(m.Chat.ID, "Привет! Зарегистрируйтесь командой /register и выберите себя из списка.")
}

func (h *Handlers) cmdRegister(m *tgbotapi.Message) error {
	// Покажем список доступных персон инлайн-кнопками
	rows := [][]tgbotapi.InlineKeyboardButton{}
	for _, name := range h.cfg.People {
		data := "bind|" + name
		rows = append(rows, []tgbotapi.InlineKeyboardButton{tgbotapi.NewInlineKeyboardButtonData(name, data)})
	}
	kb := tgbotapi.NewInlineKeyboardMarkup(rows...)
	msg := tgbotapi.NewMessage(m.Chat.ID, "Выберите себя из списка:")
	msg.ReplyMarkup = kb
	_, err := h.api.Send(msg)
	return err
}

func (h *Handlers) cmdAdd(m *tgbotapi.Message) error {
	// Добавление заявки: /add Карпов  (или Камозин). По умолчанию Active=true
	parts := strings.Fields(m.CommandArguments())
	if len(parts) == 0 { return h.reply(m.Chat.ID, "Использование: /add Карпов|Камозин") }
	teacher := parts[0]
	if !contains(h.cfg.Lesson.Teachers, teacher) { return h.reply(m.Chat.ID, "Неизвестный преподаватель") }
	if err := h.st.AddOrToggleRequest(m.Chat.ID, teacher, true); err != nil { return h.reply(m.Chat.ID, err.Error()) }
	return h.reply(m.Chat.ID, fmt.Sprintf("Заявка добавлена: %s — %s (активна)", h.cfg.Lesson.Subject, teacher))
}

func (h *Handlers) cmdToggle(m *tgbotapi.Message) error {
	// Переключить активность заявки: /toggle Карпов
	parts := strings.Fields(m.CommandArguments())
	if len(parts) == 0 { return h.reply(m.Chat.ID, "Использование: /toggle Карпов|Камозин") }
	teacher := parts[0]
	u := h.st.UserSnapshot(m.Chat.ID)
	if u == nil { return h.reply(m.Chat.ID, "Сначала /register") }
	req := u.Requests[teacher]
	active := true
	if req != nil { active = !req.Active }
	if err := h.st.AddOrToggleRequest(m.Chat.ID, teacher, active); err != nil { return h.reply(m.Chat.ID, err.Error()) }
	state := "активна"; if !active { state = "выключена" }
	return h.reply(m.Chat.ID, fmt.Sprintf("Заявка к %s теперь %s", teacher, state))
}

func (h *Handlers) cmdLessonStart(m *tgbotapi.Message) error {
	if !h.st.IsAdmin(m.From.UserName, m.From.ID) {
		return h.reply(m.Chat.ID, "Недостаточно прав")
	}
	h.st.StartLesson()
	h.dispatcher.StartLessonBroadcast()
	return h.reply(m.Chat.ID, "Урок запущен")
}

func (h *Handlers) cmdLessonStop(m *tgbotapi.Message) error {
	if !h.st.IsAdmin(m.From.UserName, m.From.ID) {
		return h.reply(m.Chat.ID, "Недостаточно прав")
	}
	h.dispatcher.StopLessonBroadcast()
	h.st.StopLesson()
	return h.reply(m.Chat.ID, "Урок остановлен")
}

func (h *Handlers) cmdStatus(m *tgbotapi.Message) error {
	state := h.st.LessonState()
	return h.reply(m.Chat.ID, "Состояние: "+string(state))
}

func (h *Handlers) onCallback(cb *tgbotapi.CallbackQuery) error {
	data := cb.Data
	// bind|<name>  — регистрация
	// accept|uid|teacher, decline|uid|teacher, finish|uid|teacher
	if strings.HasPrefix(data, "bind|") {
		name := strings.TrimPrefix(data, "bind|")
		if err := h.st.RegisterUser(cb.From.ID, name); err != nil {
			return h.answerCallback(cb, "Ошибка: "+err.Error(), true)
		}
		_ = h.answerCallback(cb, "Готово! Вы зарегистрированы как "+name, false)
		// предложим включить заявки на обоих преподов кнопками
		rows := [][]tgbotapi.InlineKeyboardButton{}
		for _, t := range h.cfg.Lesson.Teachers {
			rows = append(rows, []tgbotapi.InlineKeyboardButton{tgbotapi.NewInlineKeyboardButtonData("Включить заявку к "+t, "toggle_req|"+t)})
		}
		kb := tgbotapi.NewInlineKeyboardMarkup(rows...)
		msg := tgbotapi.NewMessage(cb.From.ID, "Вы можете включить заявки к преподавателям:")
		msg.ReplyMarkup = kb
		_, _ = h.api.Send(msg)
		return nil
	}
	if strings.HasPrefix(data, "toggle_req|") {
		teacher := strings.TrimPrefix(data, "toggle_req|")
		u := h.st.UserSnapshot(cb.From.ID)
		if u == nil { return h.answerCallback(cb, "Сначала /register", true) }
		req := u.Requests[teacher]
		active := true
		if req != nil { active = !req.Active }
		if err := h.st.AddOrToggleRequest(cb.From.ID, teacher, active); err != nil { return h.answerCallback(cb, err.Error(), true) }
		state := "активна"; if !active { state = "выключена" }
		return h.answerCallback(cb, "Заявка к "+teacher+" теперь "+state, false)
	}

	parts := strings.Split(data, "|")
	if len(parts) < 3 { return h.answerCallback(cb, "Некорректные данные", true) }
	action, uidStr, teacher := parts[0], parts[1], parts[2]
	uid, _ := strconv.ParseInt(uidStr, 10, 64)
	if uid != cb.From.ID {
		return h.answerCallback(cb, "Это приглашение не вам", true)
	}

	switch action {
	case "accept":
		return h.cbAccept(cb, teacher)
	case "decline":
		// Снимаем pending и разблокируем препода
		p := h.st.GetPending(uid)
		if p == nil || p.Teacher != teacher { return h.answerCallback(cb, "Приглашение уже неактуально", true) }
		h.st.ClearPending(uid)
		h.st.SetTeacherBusy(teacher, false)
		return h.answerCallback(cb, "Вы пропустили ход. Позовём в следующем проходе.", false)
	case "finish":
		// Завершить сессию досрочно
		s := h.st.SessionOf(teacher)
		if s == nil || s.UserID != uid { return h.answerCallback(cb, "Сессия не найдена", true) }
		h.st.EndSession(teacher)
		_ = h.answerCallback(cb, "Сессия завершена", false)
		// Уведомим очередных
		return h.notifyTeacherFreed(teacher)
	}
	return nil
}

func (h *Handlers) cbAccept(cb *tgbotapi.CallbackQuery, teacher string) error {
    p := h.st.GetPending(cb.From.ID)
    if p == nil || p.Teacher != teacher {
        return h.answerCallback(cb, "Приглашение уже неактуально", true)
    }

    // Стартуем сессию
    until := time.Now().Add(time.Duration(h.cfg.Lesson.SessionDurationMin) * time.Minute)
    h.st.ClearPending(cb.From.ID)
    h.st.StartSession(teacher, cb.From.ID, until)

    // ⚡ Удаляем заявку сразу после подтверждения
    h.st.RemoveRequest(cb.From.ID, teacher)

    _ = h.answerCallback(cb, "Вы приняли очередь. Сессия началась!", false)

    // Кнопка "Завершить сессию"
    finishData := fmt.Sprintf("finish|%d|%s", cb.From.ID, teacher)
    kb := tgbotapi.NewInlineKeyboardMarkup(
        tgbotapi.NewInlineKeyboardRow(
            tgbotapi.NewInlineKeyboardButtonData("🏁 Завершить сессию", finishData),
        ),
    )
    msg := tgbotapi.NewMessage(cb.From.ID, fmt.Sprintf("Ваш преподаватель: %s\nВремя до: %s", teacher, until.Format("15:04")))
    msg.ReplyMarkup = kb
    _, _ = h.api.Send(msg)

    // Таймер авто-завершения
    go func(tchr string) {
        <-time.After(time.Until(until))
        s := h.st.SessionOf(tchr)
        if s != nil {
            uid := h.st.EndSession(tchr)
            _ = h.notify(uid, "Ваше время истекло. Сессия завершена.")
            h.notifyTeacherFreed(tchr)
        }
    }(teacher)

    return nil
}


func (h *Handlers) notifyTeacherFreed(teacher string) error {
	// мягкое уведомление группы
	for _, uid := range h.st.SnapshotOrder() {
		_ = h.notify(uid, "Освободился преподаватель: "+teacher)
	}
	return nil
}

func (h *Handlers) answerCallback(cb *tgbotapi.CallbackQuery, text string, alert bool) error {
	resp := tgbotapi.NewCallback(cb.ID, text)
	resp.ShowAlert = alert
	_, err := h.api.Request(resp)
	return err
}

func (h *Handlers) reply(chatID int64, text string) error {
	msg := tgbotapi.NewMessage(chatID, text)
	_, err := h.api.Send(msg)
	return err
}

func (h *Handlers) notify(uid store.UserID, text string) error {
	msg := tgbotapi.NewMessage(uid, text)
	_, err := h.api.Send(msg)
	return err
}

func contains(a []string, s string) bool { for _, v := range a { if v == s { return true } } ; return false }