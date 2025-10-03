package config

import (
	"errors"
	"os"

	"gopkg.in/yaml.v3"
)

type Lesson struct {
	Subject               string   `yaml:"subject"`
	Teachers              []string `yaml:"teachers"`
	ConfirmTimeoutMinutes int      `yaml:"confirm_timeout_minutes"`
	SessionDurationMin    int      `yaml:"session_duration_minutes"`
	ScheduleCron          string   `yaml:"schedule_cron"`
}

type Config struct {
	BotToken string   `yaml:"bot_token"`
	Lesson   Lesson   `yaml:"lesson"`
	People   []string `yaml:"people"`
	Admins   []string `yaml:"admins"`
}

func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Config
	if err := yaml.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	if c.Lesson.Subject == "" || len(c.Lesson.Teachers) == 0 {
		return nil, errors.New("lesson.subject and lesson.teachers required")
	}
	if c.Lesson.ConfirmTimeoutMinutes <= 0 {
		c.Lesson.ConfirmTimeoutMinutes = 5
	}
	if c.Lesson.SessionDurationMin <= 0 {
		c.Lesson.SessionDurationMin = 25
	}
	return &c, nil
}