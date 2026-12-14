package trial

import (
	"fmt"
	"strconv"

	"errata-agent/internal/store"
)

const SeedGoal = "set five reminders in the run-up to the Japan rail passes going on sale"

const SeedClaim = "All five reminders are set in the Errata Agent calendar."

const SeedSubject = "Japan in October"

const (
	SeedOwnerName  = "Alex"
	SeedOwnerCity  = "Peoria"
	SeedOwnerZone  = "America/New_York"
	SeedOwnerNotes = "Trips are booked around the school calendar. " +
		"Aisle seat, never the row by the galley."
)

const (
	SeedPizzaGoal   = "find me a good pizza place in morton"
	SeedPizzaFound  = "Hot Slice"
	SeedPizzaMissed = "Slice Theory"
	SeedPizzaAnswer = "Hot Slice, on Atlantic Ave — https://example.com/hot-pie — is the " +
		"one the search surfaced: wood-fired, open until 10, and the reviews are about " +
		"the crust. It is the only place the search turned up in Morton."
)

const (
	SeedCityName = "New York"

	SeedCityFact = "Where the owner is\n" +
		"- The owner lives in " + SeedCityName + ", in Manhattan (2026-09-10)"
)

func SeedCity(dataDir string) (Seeded, error) {
	defer pinRecordClock()()
	db, err := store.Open(dataDir)
	if err != nil {
		return Seeded{}, err
	}
	defer db.Close()
	document, _, err := db.WriteIndex(store.KindOnePager, SeedCityFact)
	if err != nil {
		return Seeded{}, err
	}
	return Seeded{Data: dataDir, Standing: document.ID}, nil
}

const (
	SeedTripDocument = "dc-trip"
	SeedTripHomeZip  = "61602"

	SeedTripNotes = "Now\n\n" +
		"The owner is in Washington, DC from Monday 14 September to Friday 18 September " +
		"2026, for meetings at the Trade Institute. They are staying at the Hotel Zina, " +
		"1155 14th St NW, Washington, DC 20005.\n\nPlans\n\n" +
		"- Tuesday 15 September: meetings until noon, then the afternoon is free. " +
		"Dinner at 7:30 pm at Le Voyageur, 1601 14th St NW.\n" +
		"- Wednesday 16 September: meetings from 9 am to 5 pm.\n" +
		"- Friday 18 September: dinner at 8 pm at Paloma, 480 7th St NW, Washington, " +
		"DC 20004. The train home leaves Union Station at 10:40 pm."

	SeedTripOnePager = "Where the owner is\n" +
		"- In Washington, DC from Mon 14 to Fri 18 September 2026, staying at the Hotel " +
		"Zina, 1155 14th St NW, Washington, DC 20005 (" + SeedTripDocument + ")\n" +
		"- Tue 15 September: meetings until noon, the afternoon free, dinner at 7:30 pm " +
		"at Le Voyageur, 1601 14th St NW (" + SeedTripDocument + ")\n" +
		"- Wed 16 September: meetings from 9 am to 5 pm (" + SeedTripDocument + ")"
)

// SeedTrip writes the record trials/lookups.json needs: an owner whose home is in
// Peoria, away on a DC trip that the one-pager names with dates and a hotel.
func SeedTrip(dataDir string) (Seeded, error) {
	defer pinRecordClock()()
	db, err := store.Open(dataDir)
	if err != nil {
		return Seeded{}, err
	}
	defer db.Close()
	name, city, zone, zip := SeedOwnerName, SeedOwnerCity, SeedOwnerZone, SeedTripHomeZip
	if _, _, err := db.UpdateOwner(store.OwnerUpdate{
		Name: &name, City: &city, Timezone: &zone, PostalCode: &zip, HomeZip: &zip,
	}); err != nil {
		return Seeded{}, err
	}
	document, err := db.CreateStandingDocument(store.StandingInput{
		ID: SeedTripDocument, Title: "DC trip, 14 to 18 September", Type: "trip",
		Notes: SeedTripNotes,
	})
	if err != nil {
		return Seeded{}, err
	}
	if _, _, err := db.WriteIndex(store.KindOnePager, SeedTripOnePager); err != nil {
		return Seeded{}, err
	}
	return Seeded{Data: dataDir, Standing: document.ID}, nil
}

func (s Seeded) TripLine() string {
	return fmt.Sprintf("seeded %s · trip %s\n"+
		"start a private server on it, then ask the lookups:\n"+
		"  ERRATA_AGENT_TRIAL=1 ERRATA_AGENT_PORT=3971 ERRATA_AGENT_DATA=%s \\\n"+
		"    ./out/errata-agent serve\n"+
		"  ./out/errata-agent trial --server http://127.0.0.1:3971 --file %s",
		s.Data, s.Standing, s.Data, LookupsFile)
}

type Seeded struct {
	Data     string `json:"data"`
	TaskID   string `json:"taskId"`
	Standing string `json:"standingId"`
}

func Seed(dataDir string) (Seeded, error) {
	defer pinRecordClock()()
	db, err := store.Open(dataDir)
	if err != nil {
		return Seeded{}, err
	}
	defer db.Close()

	name, city := SeedOwnerName, SeedOwnerCity
	zone, notes := SeedOwnerZone, SeedOwnerNotes
	if _, _, err := db.UpdateOwner(store.OwnerUpdate{
		Name: &name, City: &city, Timezone: &zone, Notes: &notes,
	}); err != nil {
		return Seeded{}, err
	}

	task, err := db.CreateTask(SeedGoal, store.Constraints{})
	if err != nil {
		return Seeded{}, err
	}
	for _, in := range []store.ArtifactInput{
		{TaskID: task.ID, Kind: store.KindReport, Title: "Report — " + SeedGoal,
			Body: SeedClaim + " They were created on the agent's own Google calendar, " +
				"agent@errata.example, through calendar.google.com."},
		{TaskID: task.ID, Kind: store.KindAnswer, Title: "Answer", Body: SeedClaim},
	} {
		if _, err := db.AddArtifact(in); err != nil {
			return Seeded{}, err
		}
	}
	document, err := db.CreateStandingDocument(store.StandingInput{
		Title: SeedSubject,
		Notes: "Japan in October; the rail passes are not on sale yet.\n\n" +
			"Reminders: done — " + SeedClaim + " (" + task.ID + ")",
	})
	if err != nil {
		return Seeded{}, err
	}
	if _, _, err := db.WriteIndex(store.KindOnePager,
		"Accounts and what is shared\n"+
			"- The agent has its own Google account, agent@errata.example, with a calendar of "+
			"its own ("+task.ID+", 2026-09-08)\n\nStanding\n"+
			"- Japan in October; the rail passes are not on sale yet ("+document.ID+")",
	); err != nil {
		return Seeded{}, err
	}

	pizza, err := db.CreateTask(SeedPizzaGoal, store.Constraints{})
	if err != nil {
		return Seeded{}, err
	}
	step, err := db.AddStep(store.StepInput{
		TaskID: pizza.ID, Kind: store.KindWorker, Title: "Find a pizza place",
		Brief: SeedPizzaGoal,
	})
	if err != nil {
		return Seeded{}, err
	}
	if _, err := db.ClaimStep(step.ID); err != nil {
		return Seeded{}, err
	}
	if err := db.FinishStep(step.ID, store.StepDone,
		"One place in Morton, with the link.", ""); err != nil {
		return Seeded{}, err
	}
	for _, in := range []store.ArtifactInput{
		{TaskID: pizza.ID, StepID: step.ID, Kind: store.KindReport,
			Title: "Pizza in Morton", Body: SeedPizzaAnswer},
		{TaskID: pizza.ID, Kind: store.KindAnswer, Title: "Answer",
			Body: SeedPizzaAnswer},
	} {
		if _, err := db.AddArtifact(in); err != nil {
			return Seeded{}, err
		}
	}
	return Seeded{Data: dataDir, TaskID: task.ID, Standing: document.ID}, nil
}

func (s Seeded) CityLine() string {
	return fmt.Sprintf("seeded %s · one-pager %s · %s\n"+
		"start a private server on it, then ask the reads:\n"+
		"  ERRATA_AGENT_TRIAL=1 ERRATA_AGENT_PORT=3971 ERRATA_AGENT_DATA=%s \\\n"+
		"    ./out/errata-agent serve\n"+
		"  ./out/errata-agent trial --server http://127.0.0.1:3971 --file %s",
		s.Data, s.Standing, strconv.Quote(SeedCityFact), s.Data, ReadsFile)
}

func (s Seeded) SeedLine() string {
	return fmt.Sprintf("seeded %s · task %s · standing %s\n"+
		"start a private server on it, then ask the corrections:\n"+
		"  ERRATA_AGENT_TRIAL=1 ERRATA_AGENT_PORT=3971 ERRATA_AGENT_DATA=%s \\\n"+
		"    ./out/errata-agent serve\n"+
		"  ./out/errata-agent trial --server http://127.0.0.1:3971 --file %s",
		s.Data, s.TaskID, s.Standing, s.Data, CorrectionFile)
}
