package queue

import (
	"log"
	"time"
	"fmt"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"queue/internal/config"
	"queue/internal/store"
)

type Dispatcher struct {
	cfg *config.Config
	st  *store.Store
	api *tgbotapi.BotAPI

	stopCh chan struct{}
}

func NewDispatcher(cfg *config.Config, st *store.Store, api *tgbotapi.BotAPI) *Dispatcher {
	return &Dispatcher{cfg: cfg, st: st, api: api, stopCh: make(chan struct{})}
}

func (d *Dispatcher) Run() {
	// Основной цикл – каждые 2 секунды делаем проход по списку.
	for {
		select {
		case <-d.stopCh:
			return
		case <-time.After(2 * time.Second):
			if d.st.LessonState() != store.LessonRunning {
				continue
			}

			// Один проход
			order := d.st.SnapshotOrder()
			for _, uid := range order {
				// пользователь уже сходил в этом цикле – пропускаем
				if d.st.HasVisitedInCycle(uid) {
					continue
				}
				u := d.st.UserSnapshot(uid)
				if u == nil {
					continue
				}

				// Ищем первую активную заявку (приоритет в порядке из конфига)
				var chosenTeacher string
				for _, t := range d.cfg.Lesson.Teachers {
					if req, ok := u.Requests[t]; ok && req.Active {
						chosenTeacher = t
						break
					}
				}

				// Если нашли заявку и преподаватель свободен — приглашаем
				if chosenTeacher != "" && d.st.IsTeacherFree(chosenTeacher) {
					d.inviteToTeacher(u.TGID, chosenTeacher)
					// важно: только одно приглашение на пользователя в проходе
				}
			}

			// если цикл завершён, сброс
			d.st.NextCycleIfNeeded()
		}
	}
}


func (d *Dispatcher) Stop() { close(d.stopCh) }

func (d *Dispatcher) StartCron() {
	// Простейший планировщик: раз в минуту проверяем время по cron не реализуем здесь
	// Чтобы не тянуть зависимость от robfig/cron, дадим простую заглушку: админ-команды — основной способ.
	// При желании можно подключить robfig/cron.
	log.Println("cron: (заглушка) используйте админ-команды /lesson_start и /lesson_stop или добавьте robfig/cron по желанию")
}

func (d *Dispatcher) inviteToTeacher(uid store.UserID, teacher string) {
	// Блокируем учителя на время ожидания подтверждения
	if !d.st.IsTeacherFree(teacher) { return }
	d.st.SetTeacherBusy(teacher, true)
	exp := time.Now().Add(time.Duration(d.cfg.Lesson.ConfirmTimeoutMinutes) * time.Minute)
	d.st.SetPending(uid, teacher, exp)

	// Inline кнопки: Принять/Отказаться
	acceptData := callbackData("accept", uid, teacher)
	declineData := callbackData("decline", uid, teacher)
	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("✅ Принять", acceptData),
			tgbotapi.NewInlineKeyboardButtonData("❌ Пропустить", declineData),
		),
	)
	msg := tgbotapi.NewMessage(uid, "Ваш ход у преподавателя "+teacher+". У вас "+
		fmtMin(d.cfg.Lesson.ConfirmTimeoutMinutes)+" на подтверждение.")
	msg.ReplyMarkup = kb
	if _, err := d.api.Send(msg); err != nil {
		log.Printf("send invite: %v", err)
	}

	// Таймер ожидания подтверждения
	go func(user store.UserID, teach string, deadline time.Time) {
		select {
		case <-time.After(time.Until(deadline)):
			// если всё ещё pending – снимаем блокировку и идём дальше
			p := d.st.GetPending(user)
			if p != nil && p.Teacher == teach {
				d.st.ClearPending(user)
				d.st.SetTeacherBusy(teach, false)
				// уведомление об истечении времени
				_ = d.notify(user, "Время подтверждения истекло, мы позовём вас в следующем проходе.")
			}
		}
	}(uid, teacher, exp)
}

func (d *Dispatcher) StartLessonBroadcast() {
	// Оповещение всем зарегистрированным
	for _, uid := range d.st.SnapshotOrder() {
		_ = d.notify(uid, "Пара началась! Очередь запущена.")
	}
}

func (d *Dispatcher) StopLessonBroadcast() {
	for _, uid := range d.st.SnapshotOrder() {
		_ = d.notify(uid, "Пара остановлена администратором.")
	}
}

func (d *Dispatcher) notify(uid store.UserID, text string) error {
	msg := tgbotapi.NewMessage(uid, text)
	_, err := d.api.Send(msg); return err
}

func fmtMin(m int) string {
	if m == 1 { return "1 минуту" }
	if m >= 2 && m <= 4 { return fmt.Sprintf("%d минуты", m) }
	return fmt.Sprintf("%d минут", m)
}

func callbackData(action string, uid store.UserID, teacher string) string {
	return fmt.Sprintf("%s|%d|%s", action, uid, teacher)
}