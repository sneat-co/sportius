package facade4sportius

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/dal-go/dalgo/dal"
	dalrecord "github.com/dal-go/record"
	sportius "github.com/sneat-co/sneat-ext-contracts/sportius"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
	"github.com/sneat-co/sportius/backend/models4sportius"
)

var errInjected = errors.New("injected failure")

// steps counts the calls a command makes to its ports and repository and runs
// hook ahead of each. A hook error fails that call.
type steps struct {
	calls []string
	hook  func(step int, call string) error
}

func (s *steps) next(call string) error {
	s.calls = append(s.calls, call)
	return s.hook(len(s.calls), call)
}

type steppedRepository struct {
	Repository
	steps *steps
}

func (r steppedRepository) View(ctx context.Context, fn func(RepositoryReader) error) error {
	if err := r.steps.next("View"); err != nil {
		return err
	}
	return r.Repository.View(ctx, fn)
}

func (r steppedRepository) Update(ctx context.Context, fn func(RepositoryWriter) error) error {
	if err := r.steps.next("Update"); err != nil {
		return err
	}
	return r.Repository.Update(ctx, fn)
}

const (
	worldTeam           = "team-1"
	worldAsker          = "asker-contact"
	worldClub           = "club-2"
	worldPlayer         = "contact-3"
	worldGuardian       = "contact-4"
	worldApprovalTeam   = "team-3"
	worldTeamInvitation = "invite-1"
	worldClubInvitation = "invite-2"
	worldRevoked        = "invite-3"
	worldLinkedTeam     = "team-4"
)

// seedWorld stores one of everything the commands under test act on.
func seedWorld(t *testing.T, repository Repository) *fakeCorePort {
	t.Helper()
	ctx := context.Background()
	core := newFakeCorePort()
	fixture := serviceFixture{service: NewService(repository, core), core: core}
	must := func(_ any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	createTeam(t, fixture, "owner", "world-team", "World Team", sportius.JoinPolicyOpen)
	createClub(t, fixture, "owner", "world-club", "Founding Club")
	player, err := fixture.service.AddTeamPlayer(ctx, "owner", worldTeam, sportius.AddPlayerRequest{
		RequestID: "world-player", DisplayName: "Pat Player",
	})
	must(player, err)
	must(fixture.service.LinkGuardian(ctx, "owner", worldTeam, worldPlayer, sportius.LinkGuardianRequest{
		RequestID: "world-guardian", GuardianDisplayName: "Gale Guardian", RelationshipRoleID: "parent",
	}))
	createTeam(t, fixture, "owner", "world-approval", "Approval Team", sportius.JoinPolicyApprovalRequired)
	for _, invitation := range []sportius.CreateInvitationRequest{
		{RequestID: "world-team-invite", SpaceID: worldTeam, Kind: sportius.SpaceKindTeam, InviteeDisplayName: "Ira Invitee"},
		{RequestID: "world-club-invite", SpaceID: worldClub, Kind: sportius.SpaceKindClub, InviteeDisplayName: "Cam Invitee"},
		{RequestID: "world-revoked", SpaceID: worldTeam, Kind: sportius.SpaceKindTeam, InviteeDisplayName: "Rae Revoked"},
	} {
		must(fixture.service.CreateInvitation(ctx, "owner", invitation))
	}
	revoked := core.invitationTargets[worldRevoked]
	revoked.status = sportius.InvitationStatusRevoked
	core.invitationTargets[worldRevoked] = revoked
	// The host knows this member, Sportius does not yet.
	core.spaceMembers[worldApprovalTeam]["coach"] = true
	createTeam(t, fixture, "owner", "world-linked", "Linked Team", sportius.JoinPolicyInviteOnly)
	must(fixture.service.LinkTeamToClub(ctx, "owner", sportius.LinkTeamToClubRequest{
		RequestID: "world-link", TeamSpaceID: worldLinkedTeam, ClubSpaceID: worldClub,
	}))
	// The rename leaves a stale club brief on the linked team.
	must(fixture.service.UpdateClub(ctx, "owner", worldClub, sportius.UpdateClubRequest{
		RequestID: "world-rename", Name: pointer("World Club"),
	}))
	must(fixture.service.PutPersonalSport(ctx, "owner", sportius.SportTennis, sportius.PutPersonalSportRequest{}))
	// A member waits for another one to confirm that they are the coach.
	core.spaceMembers[worldApprovalTeam]["asker"] = true
	must(nil, repository.Update(ctx, func(writer RepositoryWriter) error {
		team, _ := writer.GetTeam(worldApprovalTeam)
		team.Participants[worldAsker] = sportius.Participant{
			ContactID: worldAsker, UserID: "asker", DisplayName: "Ash Asker", RoleIDs: roleIDs(sportius.RolePlayer), SpaceMember: true,
		}
		team.MemberUserRoles["asker"] = roleIDs(sportius.RolePlayer)
		team.RequestedRoles["asker"] = roleIDs(sportius.RoleCoach)
		writer.PutTeam(team)
		return nil
	}))
	return core
}

// seedDalgoWorld copies the seeded world into a database. Its storage calls are
// not counted.
func seedDalgoWorld(t *testing.T) (*faultDB, *fakeCorePort) {
	t.Helper()
	memory := NewMemoryRepository()
	core := seedWorld(t, memory)
	db := sneatcoretesting.NewInMemoryTestDB()
	if err := NewDalgoRepository(db).Update(context.Background(), func(writer RepositoryWriter) error {
		for _, team := range memory.state.teams {
			writer.PutTeam(team)
		}
		for _, club := range memory.state.clubs {
			writer.PutClub(club)
		}
		for _, invitation := range memory.state.invitations {
			writer.PutInvitation(invitation)
		}
		for _, profile := range memory.state.profiles {
			writer.PutPersonalProfile(profile)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return &faultDB{DB: db}, core
}

type command func(context.Context, *Service) error

// ran adapts a facade method call to a command.
func ran[T any](_ T, err error) error { return err }

// commandCase is one state-changing or reading facade call against the seeded
// world. conflicting reuses the request ID with another payload.
type commandCase struct {
	run         command
	conflicting command
	// creates marks commands whose write does not need a stored record.
	creates bool
	// wantErr is the outcome of an undisturbed run, nil for success.
	wantErr error
}

func roleIDs(ids ...sportius.RoleID) []sportius.RoleID { return ids }

func pointer[T any](v T) *T { return &v }

func commandCases() map[string]commandCase {
	createTeamCommand := func(name string) command {
		return func(ctx context.Context, s *Service) error {
			return ran(s.CreateTeam(ctx, "owner", sportius.CreateTeamRequest{
				RequestID: "new", Name: name, SportID: sportius.SportRugby, CreatorRoleIDs: roleIDs(sportius.RoleCoach),
			}))
		}
	}
	createClubCommand := func(name string) command {
		return func(ctx context.Context, s *Service) error {
			return ran(s.CreateClub(ctx, "owner", sportius.CreateClubRequest{
				RequestID: "new", Name: name, CreatorRoleIDs: roleIDs(sportius.RolePresident),
			}))
		}
	}
	updateTeam := func(name string) command {
		return func(ctx context.Context, s *Service) error {
			return ran(s.UpdateTeam(ctx, "owner", worldTeam, sportius.UpdateTeamRequest{RequestID: "new", Name: &name}))
		}
	}
	updateClub := func(name string) command {
		return func(ctx context.Context, s *Service) error {
			return ran(s.UpdateClub(ctx, "owner", worldClub, sportius.UpdateClubRequest{RequestID: "new", Name: &name}))
		}
	}
	join := func(actor, teamID string, role sportius.RoleID) command {
		return func(ctx context.Context, s *Service) error {
			return ran(s.JoinTeam(ctx, actor, teamID, sportius.JoinTeamRequest{RequestID: "new", RoleIDs: roleIDs(role)}))
		}
	}
	addPlayer := func(name string) command {
		return func(ctx context.Context, s *Service) error {
			return ran(s.AddTeamPlayer(ctx, "owner", worldTeam, sportius.AddPlayerRequest{RequestID: "new", DisplayName: name, UserID: "member"}))
		}
	}
	addClubStaff := func(name string) command {
		return func(ctx context.Context, s *Service) error {
			return ran(s.AddClubStaff(ctx, "owner", worldClub, sportius.AddStaffRequest{
				RequestID: "new", DisplayName: name, UserID: "coach", RoleIDs: roleIDs(sportius.RoleCoach),
			}))
		}
	}
	linkGuardian := func(relationship string) command {
		return func(ctx context.Context, s *Service) error {
			return ran(s.LinkGuardian(ctx, "owner", worldTeam, worldPlayer, sportius.LinkGuardianRequest{
				RequestID: "new", GuardianDisplayName: "Second Guardian", RelationshipRoleID: relationship,
			}))
		}
	}
	setRoles := func(kind sportius.SpaceKind, spaceID, contactID string, role sportius.RoleID) command {
		return func(ctx context.Context, s *Service) error {
			return ran(s.SetParticipantRoles(ctx, "owner", kind, spaceID, contactID, sportius.SetParticipantRolesRequest{
				RequestID: "new", RoleIDs: roleIDs(role),
			}))
		}
	}
	linkTeam := func(teamID string) command {
		return func(ctx context.Context, s *Service) error {
			return ran(s.LinkTeamToClub(ctx, "owner", sportius.LinkTeamToClubRequest{
				RequestID: "new", TeamSpaceID: teamID, ClubSpaceID: worldClub,
			}))
		}
	}
	invite := func(role sportius.RoleID) command {
		return func(ctx context.Context, s *Service) error {
			return ran(s.CreateInvitation(ctx, "owner", sportius.CreateInvitationRequest{
				RequestID: "new", SpaceID: worldTeam, Kind: sportius.SpaceKindTeam,
				InviteeDisplayName: "New Invitee", SuggestedRoleIDs: roleIDs(role),
			}))
		}
	}
	accept := func(invitationID, token string) command {
		return func(ctx context.Context, s *Service) error {
			return ran(s.AcceptInvitation(ctx, "member", invitationID, sportius.AcceptInvitationRequest{RequestID: "new", ClaimToken: token}))
		}
	}
	decide := func(approve bool) command {
		return func(ctx context.Context, s *Service) error {
			return ran(s.DecideRoleRequest(ctx, "owner", sportius.SpaceKindTeam, worldApprovalTeam, RoleRequestDecision{
				ContactID: worldAsker, RoleIDs: roleIDs(sportius.RoleCoach), Approve: approve,
			}))
		}
	}
	return map[string]commandCase{
		"JoinOpenTeamAsStaff": {run: join("member", worldTeam, sportius.RoleCoach)},
		"JoinByInvitationAsStaff": {run: func(ctx context.Context, s *Service) error {
			return ran(s.JoinTeam(ctx, "member", worldTeam, sportius.JoinTeamRequest{
				RequestID: "new", InvitationID: worldTeamInvitation, ClaimToken: "token-1", RoleIDs: roleIDs(sportius.RoleCoach),
			}))
		}},
		"AcceptClubInvitationAsStaff": {run: func(ctx context.Context, s *Service) error {
			return ran(s.AcceptInvitation(ctx, "member", worldClubInvitation, sportius.AcceptInvitationRequest{
				RequestID: "new", ClaimToken: "token-2", RoleIDs: roleIDs(sportius.RolePresident),
			}))
		}},
		"ApproveRole": {run: decide(true)},
		"RejectRole":  {run: decide(false)},
		"ListRoleRequests": {run: func(ctx context.Context, s *Service) error {
			return ran(s.ListRoleRequests(ctx, "owner", sportius.SpaceKindTeam, worldApprovalTeam))
		}},
		"CreateTeam":                  {run: createTeamCommand("New Team"), conflicting: createTeamCommand("Other Team"), creates: true},
		"CreateClub":                  {run: createClubCommand("New Club"), conflicting: createClubCommand("Other Club"), creates: true},
		"UpdateTeam":                  {run: updateTeam("Renamed"), conflicting: updateTeam("Renamed Otherwise")},
		"UpdateClub":                  {run: updateClub("Renamed"), conflicting: updateClub("Renamed Otherwise")},
		"JoinOpenTeam":                {run: join("member", worldTeam, sportius.RolePlayer), conflicting: join("member", worldTeam, sportius.RoleCoach)},
		"JoinApprovalTeam":            {run: join("member", worldApprovalTeam, sportius.RolePlayer), conflicting: join("member", worldApprovalTeam, sportius.RoleCoach)},
		"JoinTeamAsMember":            {run: join("owner", worldTeam, sportius.RolePlayer), conflicting: join("owner", worldTeam, sportius.RoleOfficial)},
		"AddTeamPlayer":               {run: addPlayer("New Player"), conflicting: addPlayer("Other Player")},
		"AddClubStaff":                {run: addClubStaff("New Staff"), conflicting: addClubStaff("Other Staff")},
		"LinkGuardian":                {run: linkGuardian("parent"), conflicting: linkGuardian("carer")},
		"SetTeamRoles":                {run: setRoles(sportius.SpaceKindTeam, worldTeam, "contact-1", sportius.RolePlayer), conflicting: setRoles(sportius.SpaceKindTeam, worldTeam, "contact-1", sportius.RoleOfficial)},
		"SetClubRoles":                {run: setRoles(sportius.SpaceKindClub, worldClub, "contact-2", sportius.RoleTreasurer), conflicting: setRoles(sportius.SpaceKindClub, worldClub, "contact-2", sportius.RoleCoach)},
		"LinkTeamToClub":              {run: linkTeam(worldTeam), conflicting: linkTeam(worldApprovalTeam)},
		"CreateInvitation":            {creates: true, run: invite(sportius.RolePlayer), conflicting: invite(sportius.RoleCoach)},
		"AcceptTeamInvitation":        {run: accept(worldTeamInvitation, "token-1")},
		"AcceptClubInvitation":        {run: accept(worldClubInvitation, "token-2")},
		"AcceptRevoked":               {run: accept(worldRevoked, "token-3"), wantErr: ErrConflict},
		"JoinTeamAsUnprojectedMember": {run: join("coach", worldApprovalTeam, sportius.RolePlayer)},
		"InviteToClub": {creates: true, run: func(ctx context.Context, s *Service) error {
			return ran(s.CreateInvitation(ctx, "owner", sportius.CreateInvitationRequest{
				RequestID: "new", SpaceID: worldClub, Kind: sportius.SpaceKindClub, InviteeDisplayName: "New Invitee",
			}))
		}},
		"InviteContact": {creates: true, run: func(ctx context.Context, s *Service) error {
			return ran(s.CreateInvitation(ctx, "owner", sportius.CreateInvitationRequest{
				RequestID: "new", SpaceID: worldTeam, Kind: sportius.SpaceKindTeam, ContactID: worldPlayer,
			}))
		}},
		"RepeatInvitation": {run: func(ctx context.Context, s *Service) error {
			return ran(s.CreateInvitation(ctx, "owner", sportius.CreateInvitationRequest{
				RequestID: "world-team-invite", SpaceID: worldTeam, Kind: sportius.SpaceKindTeam, InviteeDisplayName: "Ira Invitee",
			}))
		}},
		"JoinByInvitation": {run: func(ctx context.Context, s *Service) error {
			return ran(s.JoinTeam(ctx, "member", worldTeam, sportius.JoinTeamRequest{
				RequestID: "new", InvitationID: worldTeamInvitation, ClaimToken: "token-1",
			}))
		}},
		"GetTeamInvitation": {run: func(ctx context.Context, s *Service) error {
			return ran(s.GetInvitation(ctx, "member", worldTeamInvitation, "token-1"))
		}},
		"GetClubInvitation": {run: func(ctx context.Context, s *Service) error {
			return ran(s.GetInvitation(ctx, "member", worldClubInvitation, "token-2"))
		}},
		"GetRevokedInvitation": {run: func(ctx context.Context, s *Service) error {
			return ran(s.GetInvitation(ctx, "member", worldRevoked, "token-3"))
		}},
		"GetTeam": {run: func(ctx context.Context, s *Service) error { return ran(s.GetTeam(ctx, "owner", worldLinkedTeam)) }},
		"GetClub": {run: func(ctx context.Context, s *Service) error { return ran(s.GetClub(ctx, "owner", worldClub)) }},
		"GetTeamPlayer": {run: func(ctx context.Context, s *Service) error {
			return ran(s.GetTeamPlayer(ctx, "owner", worldTeam, worldPlayer))
		}},
		"ListTeamGuardians": {run: func(ctx context.Context, s *Service) error { return ran(s.ListTeamGuardians(ctx, "owner", worldTeam)) }},
		"ResolveRoster": {run: func(ctx context.Context, s *Service) error {
			return ran(s.ResolveTwoPlayerRoster(ctx, sportius.TwoPlayerRosterRequest{TeamSpaceID: worldTeam}))
		}, wantErr: ErrConflict},
		"GetHome":            {creates: true, run: func(ctx context.Context, s *Service) error { return ran(s.GetHome(ctx, "owner")) }},
		"GetPersonalProfile": {creates: true, run: func(ctx context.Context, s *Service) error { return ran(s.GetPersonalProfile(ctx, "owner")) }},
		"PutPersonalSport": {creates: true, run: func(ctx context.Context, s *Service) error {
			return ran(s.PutPersonalSport(ctx, "owner", sportius.SportGaelic, sportius.PutPersonalSportRequest{}))
		}},
		"DeletePersonalSport": {creates: true, run: func(ctx context.Context, s *Service) error {
			return ran(s.DeletePersonalSport(ctx, "owner", sportius.SportTennis))
		}},
		"SearchTeams": {creates: true, run: func(ctx context.Context, s *Service) error {
			return ran(s.SearchTeams(ctx, "owner", sportius.SearchRequest{Name: "World Team", SportID: sportius.SportBasketball, Locality: "Dublin"}))
		}},
		"SearchClubs": {creates: true, run: func(ctx context.Context, s *Service) error {
			return ran(s.SearchClubs(ctx, "owner", sportius.SearchRequest{Name: "World Club", Locality: "Dublin"}))
		}},
	}
}

func eachCommand(t *testing.T, test func(t *testing.T, c commandCase)) {
	for name, c := range commandCases() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			test(t, c)
		})
	}
}

// disturb runs a command once per step it takes, calling hook ahead of that
// one step, and hands every disturbed run to check. clean is a service over
// the same world without any disturbance.
func disturb(
	t *testing.T, run command,
	hook func(call string, clean *Service, repository *MemoryRepository) error,
	check func(call string, err error, clean *Service, repository *MemoryRepository),
) {
	t.Helper()
	for at := 1; ; at++ {
		repository := NewMemoryRepository()
		core := seedWorld(t, repository)
		clean := NewService(repository, core)
		var service *Service
		counted := &steps{}
		counted.hook = func(step int, call string) error {
			if step != at {
				return nil
			}
			core.before = nil
			err := hook(call, clean, repository)
			core.before = counted.next
			return err
		}
		service = NewService(steppedRepository{Repository: repository, steps: counted}, core)
		core.before = counted.next
		err := run(context.Background(), service)
		core.before = nil
		if len(counted.calls) < at {
			if at == 1 {
				t.Fatal("command took no steps")
			}
			return
		}
		check(counted.calls[at-1], err, clean, repository)
	}
}

// undisturbed returns the state a single successful run leaves behind.
func undisturbed(t *testing.T, c commandCase) memoryState {
	t.Helper()
	repository := NewMemoryRepository()
	core := seedWorld(t, repository)
	if err := c.run(context.Background(), NewService(repository, core)); !errors.Is(err, c.wantErr) {
		t.Fatalf("undisturbed run: %v, want %v", err, c.wantErr)
	}
	return repository.state
}

func requireState(t *testing.T, when string, got, want memoryState) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("state after %s:\n got %+v\nwant %+v", when, got, want)
	}
}

// Whichever port call fails, the failure is reported and running the same
// command again finishes the job exactly once.
func TestCommandsReportFailuresAndRecoverWhenRepeated(t *testing.T) {
	eachCommand(t, func(t *testing.T, c commandCase) {
		want := undisturbed(t, c)
		disturb(t, c.run,
			func(string, *Service, *MemoryRepository) error { return errInjected },
			func(call string, err error, clean *Service, repository *MemoryRepository) {
				if !errors.Is(err, errInjected) {
					t.Fatalf("failure of %s reported as %v", call, err)
				}
				if err = c.run(context.Background(), clean); !errors.Is(err, c.wantErr) {
					t.Fatalf("repeated after failed %s: %v, want %v", call, err, c.wantErr)
				}
				requireState(t, "repeating a failed "+call, repository.state, want)
			})
	})
}

// A duplicate delivery that completes between any two steps changes nothing.
func TestConcurrentDuplicateCommandsConverge(t *testing.T) {
	eachCommand(t, func(t *testing.T, c commandCase) {
		want := undisturbed(t, c)
		disturb(t, c.run,
			func(call string, clean *Service, _ *MemoryRepository) error {
				if err := c.run(context.Background(), clean); !errors.Is(err, c.wantErr) {
					t.Fatalf("duplicate before %s: %v", call, err)
				}
				return nil
			},
			func(call string, err error, clean *Service, repository *MemoryRepository) {
				var contractError *sportius.Error
				if errors.As(err, &contractError) && contractError.Retryable {
					// The command noticed that its reads went stale.
					err = c.run(context.Background(), clean)
				}
				if !errors.Is(err, c.wantErr) {
					t.Fatalf("command after duplicate before %s: %v, want %v", call, err, c.wantErr)
				}
				requireState(t, "duplicate before "+call, repository.state, want)
			})
	})
}

// Two payloads racing under one request ID cannot both win.
func TestConcurrentRequestIDReuseLetsOnePayloadWin(t *testing.T) {
	eachCommand(t, func(t *testing.T, c commandCase) {
		if c.conflicting == nil {
			return
		}
		var racer error
		disturb(t, c.run,
			func(_ string, clean *Service, _ *MemoryRepository) error {
				racer = c.conflicting(context.Background(), clean)
				return nil
			},
			func(call string, err error, _ *Service, _ *MemoryRepository) {
				won, lost := err, racer
				if won != nil {
					won, lost = racer, err
				}
				if won != nil || !errors.Is(lost, ErrConflict) {
					t.Fatalf("race before %s: command=%v racer=%v, want one success and one conflict", call, err, racer)
				}
			})
	})
}

// Records deleted while a command runs are reported, never recreated.
func TestCommandsReportRecordsDeletedMeanwhile(t *testing.T) {
	eachCommand(t, func(t *testing.T, c commandCase) {
		if c.creates {
			return
		}
		disturb(t, c.run,
			func(_ string, _ *Service, repository *MemoryRepository) error {
				repository.state = newMemoryState()
				return nil
			},
			func(call string, err error, _ *Service, repository *MemoryRepository) {
				if call == "Update" && !errors.Is(err, ErrNotFound) {
					t.Fatalf("deletion before %s reported as %v", call, err)
				}
				if len(repository.state.teams)+len(repository.state.clubs) != 0 {
					t.Fatalf("deletion before %s: records were recreated", call)
				}
			})
	})
}

// faultDB fails the failAt-th storage operation made inside a transaction.
type faultDB struct {
	dal.DB
	failAt int
	calls  []string
}

func (f *faultDB) fail(operation string) error {
	f.calls = append(f.calls, operation)
	if len(f.calls) == f.failAt {
		return errInjected
	}
	return nil
}

func (f *faultDB) RunReadonlyTransaction(ctx context.Context, worker dal.ROTxWorker, options ...dal.TransactionOption) error {
	return f.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		return worker(ctx, faultReadTx{ReadTransaction: tx, db: f})
	}, options...)
}

func (f *faultDB) RunReadwriteTransaction(ctx context.Context, worker dal.RWTxWorker, options ...dal.TransactionOption) error {
	return f.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return worker(ctx, faultTx{ReadwriteTransaction: tx, db: f})
	}, options...)
}

type faultReadTx struct {
	dal.ReadTransaction
	db *faultDB
}

func (t faultReadTx) Get(ctx context.Context, r dalrecord.Record) error {
	if err := t.db.fail("Get " + r.Key().String()); err != nil {
		return err
	}
	return t.ReadTransaction.Get(ctx, r)
}

func (t faultReadTx) ExecuteQueryToRecordsReader(ctx context.Context, query dal.Query) (dal.RecordsReader, error) {
	if err := t.db.fail("Query"); err != nil {
		return nil, err
	}
	return t.ReadTransaction.ExecuteQueryToRecordsReader(ctx, query)
}

type faultTx struct {
	dal.ReadwriteTransaction
	db *faultDB
}

func (t faultTx) Get(ctx context.Context, r dalrecord.Record) error {
	if err := t.db.fail("tx.Get " + r.Key().String()); err != nil {
		return err
	}
	return t.ReadwriteTransaction.Get(ctx, r)
}

func (t faultTx) ExecuteQueryToRecordsReader(ctx context.Context, query dal.Query) (dal.RecordsReader, error) {
	if err := t.db.fail("tx.Query"); err != nil {
		return nil, err
	}
	return t.ReadwriteTransaction.ExecuteQueryToRecordsReader(ctx, query)
}

func (t faultTx) Set(ctx context.Context, r dalrecord.Record) error {
	if err := t.db.fail("tx.Set " + r.Key().String()); err != nil {
		return err
	}
	return t.ReadwriteTransaction.Set(ctx, r)
}

// A storage failure is reported as such, not as a missing record, whichever
// read or write of whichever command it hits.
func TestDalgoRepositoryReportsStorageFailures(t *testing.T) {
	eachCommand(t, func(t *testing.T, c commandCase) {
		for failAt := 1; ; failAt++ {
			db, core := seedDalgoWorld(t)
			db.failAt = failAt
			err := c.run(context.Background(), NewService(NewDalgoRepository(db), core))
			if len(db.calls) < failAt {
				if !errors.Is(err, c.wantErr) {
					t.Fatalf("without a failure: %v, want %v", err, c.wantErr)
				}
				return
			}
			if !errors.Is(err, errInjected) {
				t.Fatalf("failure of %q reported as %v", db.calls[failAt-1], err)
			}
		}
	})
}

// Both repositories behave the same for every command.
func TestDalgoAndMemoryRepositoriesAgree(t *testing.T) {
	eachCommand(t, func(t *testing.T, c commandCase) {
		want := undisturbed(t, c)
		db, core := seedDalgoWorld(t)
		repository := NewDalgoRepository(db)
		if err := c.run(context.Background(), NewService(repository, core)); !errors.Is(err, c.wantErr) {
			t.Fatalf("error = %v, want %v", err, c.wantErr)
		}
		got := newMemoryState()
		if err := repository.View(context.Background(), func(reader RepositoryReader) error {
			for _, team := range reader.ListTeams() {
				got.teams[team.Profile.SpaceID] = team
			}
			for _, club := range reader.ListClubs() {
				got.clubs[club.Profile.SpaceID] = club
			}
			for id := range want.invitations {
				got.invitations[id], _ = reader.GetInvitation(id)
			}
			for id, profile := range want.profiles {
				got.profiles[id], _ = reader.GetPersonalProfile(PersonalProfileRef{SpaceID: id, UserID: profile.UserID})
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		got.teamSearchRecords, got.clubSearchRecords = want.teamSearchRecords, want.clubSearchRecords
		got.invitationRequestKeys = want.invitationRequestKeys
		requireState(t, "running on dalgo", got, want)
	})
}

// storedTeam and storedClub read the persisted projections.
func storedTeam(t *testing.T, repository *MemoryRepository, id string) models4sportius.TeamRecord {
	t.Helper()
	team, ok := repository.state.teams[id]
	if !ok {
		t.Fatalf("team %q is not stored", id)
	}
	return team
}
