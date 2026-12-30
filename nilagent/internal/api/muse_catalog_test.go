package api

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/mrjvadi/nilagent/internal/settings"
)

func TestMuseCatalogCoversFeatureSwitches(t *testing.T) {
	s := settings.Default("PRIVATE-MODEL")
	baseline := museCatalog(s)
	v := reflect.ValueOf(&s.Features).Elem()
	for i := 0; i < v.NumField(); i++ {
		original := v.Field(i).Bool()
		v.Field(i).SetBool(!original)
		changed := museCatalog(s)
		differences := 0
		for j := range baseline {
			if baseline[j] != changed[j] {
				differences++
			}
		}
		if differences == 0 {
			t.Errorf("feature %s is absent", v.Type().Field(i).Name)
		}
		v.Field(i).SetBool(original)
	}
}

func TestMuseCatalogDoesNotDiscloseOperatorText(t *testing.T) {
	s := settings.Default("PRIVATE-MODEL")
	s.Persona.Name = "PRIVATE-NAME"
	s.Persona.Character = "PRIVATE-CHARACTER"
	s.Persona.Rules = "PRIVATE-RULES"
	s.Persona.Greeting = "PRIVATE-GREETING"
	s.Persona.LearningGuide = "PRIVATE-LEARNING"
	s.Persona.ReviewGuide = "PRIVATE-REVIEW"
	s.Groups.ChatIDs = []int64{-1234567890}
	data, err := json.Marshal(museCatalog(s))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"PRIVATE-", "1234567890"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("disclosed %s", secret)
		}
	}
	for _, item := range museCatalog(s) {
		if item.Section == "" || item.Title == "" || item.Detail == "" || item.State == "" {
			t.Fatalf("incomplete item: %+v", item)
		}
		if strings.ContainsAny(item.Detail+item.State, "۰۱۲۳۴۵۶۷۸۹٠١٢٣٤٥٦٧٨٩") {
			t.Fatalf("non-Latin digits: %+v", item)
		}
	}
}

func TestMuseCatalogLearningAndZeroLimits(t *testing.T) {
	s := settings.Default("model")
	find := func(title string) museItem {
		t.Helper()
		for _, item := range museCatalog(s) {
			if item.Title == title {
				return item
			}
		}
		t.Fatalf("missing %s", title)
		return museItem{}
	}
	if find("بازبین جداگانه").State != "خاموش در تنظیمات" {
		t.Fatal("empty review guide must disable reviewer")
	}
	s.Persona.ReviewGuide = "review"
	if find("بازبین جداگانه").State != "روشن در تنظیمات" {
		t.Fatal("configured reviewer absent")
	}
	s.Limits.DailyLearning = 0
	if find("بازبین جداگانه").State != "خاموش در تنظیمات" {
		t.Fatal("review must depend on learning budget")
	}
	if find("سقف 5 ساعته").State != "بدون سقف 5 ساعته" {
		t.Fatal("zero five-hour limit misrepresented")
	}
	s.Access.FiveHourLimit = 30
	if find("سقف 5 ساعته").State != "30 پاسخ در 5 ساعت" {
		t.Fatal("five-hour limit absent")
	}
}
