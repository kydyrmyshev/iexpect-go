package gen

import (
	"fmt"
	"math/rand/v2"
	"strings"
)

type nameSet struct {
	maleFirst   []string
	femaleFirst []string
	// Фамилии в мужской форме на -ов/-ев/-ин; женская = + "а".
	lastNames []string
	// Отчества: [мужское, женское].
	middle [][2]string
}

var nameSets = map[string]nameSet{
	"ru": {
		maleFirst: []string{"Александр", "Дмитрий", "Максим", "Сергей", "Андрей", "Алексей", "Артём",
			"Илья", "Кирилл", "Михаил", "Никита", "Иван", "Егор", "Роман", "Павел"},
		femaleFirst: []string{"Анна", "Мария", "Елена", "Ольга", "Наталья", "Екатерина", "Татьяна",
			"Ирина", "Светлана", "Юлия", "Дарья", "Алина", "Ксения", "Виктория", "Полина"},
		lastNames: []string{"Иванов", "Смирнов", "Кузнецов", "Попов", "Васильев", "Петров", "Соколов",
			"Михайлов", "Новиков", "Фёдоров", "Морозов", "Волков", "Алексеев", "Лебедев", "Семёнов", "Егоров"},
		middle: [][2]string{
			{"Александрович", "Александровна"}, {"Дмитриевич", "Дмитриевна"}, {"Сергеевич", "Сергеевна"},
			{"Андреевич", "Андреевна"}, {"Алексеевич", "Алексеевна"}, {"Михайлович", "Михайловна"},
			{"Иванович", "Ивановна"}, {"Николаевич", "Николаевна"}, {"Петрович", "Петровна"},
			{"Викторович", "Викторовна"}, {"Владимирович", "Владимировна"}, {"Олегович", "Олеговна"},
		},
	},
	"kg": {
		maleFirst: []string{"Азамат", "Бакыт", "Нурлан", "Эрлан", "Темирлан", "Айбек", "Улан", "Талант",
			"Канат", "Бекжан", "Данияр", "Нурбек", "Алмаз", "Чынгыз", "Мирлан"},
		femaleFirst: []string{"Айгерим", "Айпери", "Жылдыз", "Назгуль", "Гульнара", "Айжан", "Бермет",
			"Асель", "Динара", "Чолпон", "Нургуль", "Мээрим", "Айзада", "Каныкей", "Элнура"},
		lastNames: []string{"Асанов", "Токтогулов", "Абдыкадыров", "Садыков", "Жумабеков", "Мамытов",
			"Осмонов", "Сатыбалдиев", "Исаков", "Алиев", "Керимбеков", "Турдубаев", "Эсенов", "Кадыров"},
		middle: [][2]string{
			{"Бакытович", "Бакытовна"}, {"Нурланович", "Нурлановна"}, {"Эрланович", "Эрлановна"},
			{"Уланович", "Улановна"}, {"Канатович", "Канатовна"}, {"Талантович", "Талантовна"},
			{"Алмазович", "Алмазовна"}, {"Мирланович", "Мирлановна"}, {"Айбекович", "Айбековна"},
			{"Азаматович", "Азаматовна"}, {"Нурбекович", "Нурбековна"}, {"Асанович", "Асановна"},
		},
	},
}

func nameSetFor(lang string) (nameSet, error) {
	ns, ok := nameSets[strings.ToLower(lang)]
	if !ok {
		return nameSet{}, fmt.Errorf("unknown language %q (use ru or kg)", lang)
	}
	return ns, nil
}

// gender: "m"/"f"/"" (случайно).
func gender(r *rand.Rand, g string) (string, error) {
	switch strings.ToLower(g) {
	case "":
		if r.IntN(2) == 0 {
			return "m", nil
		}
		return "f", nil
	case "m", "male", "м":
		return "m", nil
	case "f", "female", "ж":
		return "f", nil
	}
	return "", fmt.Errorf("unknown gender %q (use m or f)", g)
}

func pick(r *rand.Rand, list []string) string { return list[r.IntN(len(list))] }

type person struct {
	first, last, middle, gender string
}

func makePerson(r *rand.Rand, args []string) (person, error) {
	ns, err := nameSetFor(arg(args, 0, "ru"))
	if err != nil {
		return person{}, err
	}
	g, err := gender(r, arg(args, 1, ""))
	if err != nil {
		return person{}, err
	}
	p := person{gender: g, last: pick(r, ns.lastNames)}
	m := ns.middle[r.IntN(len(ns.middle))]
	if g == "m" {
		p.first, p.middle = pick(r, ns.maleFirst), m[0]
	} else {
		p.first, p.middle = pick(r, ns.femaleFirst), m[1]
		p.last += "а"
	}
	return p, nil
}

// ${fake.fio(ru)} / ${fake.fio(kg,f)} -> "Иванова Анна Сергеевна" (пол согласован).
func genFIO(r *rand.Rand, args []string) (any, error) {
	p, err := makePerson(r, args)
	if err != nil {
		return nil, err
	}
	return p.last + " " + p.first + " " + p.middle, nil
}

func genFirstName(r *rand.Rand, args []string) (any, error) {
	p, err := makePerson(r, args)
	return p.first, err
}

func genLastName(r *rand.Rand, args []string) (any, error) {
	p, err := makePerson(r, args)
	return p.last, err
}

func genMiddleName(r *rand.Rand, args []string) (any, error) {
	p, err := makePerson(r, args)
	return p.middle, err
}

// ${fake.person(kg)} — объект, части которого согласованы между собой:
//
//	vars:
//	  p: ${fake.person(kg)}
//	body:
//	  lastName: ${p.lastName}
//	  firstName: ${p.firstName}
func genPerson(r *rand.Rand, args []string) (any, error) {
	p, err := makePerson(r, args)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"firstName":  p.first,
		"lastName":   p.last,
		"middleName": p.middle,
		"fullName":   p.last + " " + p.first + " " + p.middle,
		"gender":     p.gender,
	}, nil
}
