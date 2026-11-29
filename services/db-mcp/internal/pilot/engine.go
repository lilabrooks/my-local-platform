package pilot

import "errors"

// Engine selects one operator-owned fixture. The caller can request only its target.
type Engine string

const (
	MySQL    Engine = "mysql"
	Postgres Engine = "postgres"
	MongoDB  Engine = "mongodb"
)

func ParseEngine(value string) (Engine, error) {
	if value == "" {
		return MySQL, nil
	}
	return explicitEngine(value)
}

// A paid pilot must name its engine even when the expected target is MySQL.
func explicitEngine(value string) (Engine, error) {
	engine := Engine(value)
	if engine.Port() == 0 {
		return "", errors.New("PILOT_ENGINE must be mysql, postgres or mongodb")
	}
	return engine, nil
}

func (e Engine) Target() string { return "pilot-" + string(e) }

func (e Engine) Port() int {
	switch e {
	case MySQL:
		return 3306
	case Postgres:
		return 5432
	case MongoDB:
		return 27017
	default:
		return 0
	}
}
