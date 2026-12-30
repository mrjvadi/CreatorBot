package memberv1

import "testing"

func TestWhichStatusesCountAsInTheChat(t *testing.T) {
	in := map[Status]bool{
		StatusCreator: true, StatusAdministrator: true, StatusMember: true, StatusRestricted: true,
		StatusLeft: false, StatusKicked: false, StatusUnknown: false, Status("weird"): false,
	}
	for s, want := range in {
		if got := s.InChat(); got != want {
			t.Errorf("%s.InChat() = %v, want %v", s, got, want)
		}
	}
}

func TestARequestNamesEverythingItNeeds(t *testing.T) {
	good := CheckRequest{Caller: "inst_1", ChatID: -1001, TelegramID: 42}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []CheckRequest{
		{ChatID: -1, TelegramID: 1},
		{Caller: "x", TelegramID: 1},
		{Caller: "x", ChatID: -1},
	} {
		if err := bad.Validate(); err == nil {
			t.Errorf("%+v must be refused", bad)
		}
	}
}
