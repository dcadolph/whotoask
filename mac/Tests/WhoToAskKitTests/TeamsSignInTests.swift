import Foundation
import Testing
import WhoToAskCore

@testable import WhoToAskKit

// TeamsSignInTests check the Microsoft Teams card's Sign In and Sign Out through the real core,
// with secrets held in memory. Every answer here is refused before the code exchange, so no test
// reaches Microsoft.
@MainActor
struct TeamsSignInTests {
    // signIn is a settings model over a fresh data directory whose core reads and stores secrets in
    // the same memory store the model does, with the clock at a fixed time.
    struct SignIn {
        // model is the settings model under test.
        let model: SettingsModel
        // secrets is the store the model and the core share.
        let secrets: MemorySecrets
        // dir is the data directory, removed by the caller.
        let dir: URL
    }

    // signIn returns a settings model over a fresh data directory holding stored.
    static func signIn(_ stored: [String: String] = [:]) throws -> SignIn {
        let defaults = try #require(UserDefaults(suiteName: "whotoask-test-\(UUID().uuidString)"))
        let secrets = MemorySecrets()
        secrets.values = stored
        let dir = tempDir("whotoask-data")
        let core = CoreMemorySecrets(secrets)
        let model = SettingsModel(dir: dir, open: { try Core.open(dir: dir, key: "", secrets: core) },
                                  secrets: secrets, places: MemoryPlaces(), defaults: defaults)
        return SignIn(model: model, secrets: secrets, dir: dir)
    }

    // answer returns the address the sign-in page would send back to, carrying query.
    static func answer(_ query: [String: String]) -> URL {
        var parts = URLComponents(url: Core.teamsRedirect, resolvingAgainstBaseURL: false)!
        parts.queryItems = query.sorted { $0.key < $1.key }.map { URLQueryItem(name: $0.key, value: $0.value) }
        return parts.url!
    }

    // state reads the state the sign-in page was opened with.
    static func state(_ page: URL) -> String {
        URLComponents(url: page, resolvingAgainstBaseURL: false)?.queryItems?.first { $0.name == "state" }?.value ?? ""
    }

    // Test 0: Sign In opens Microsoft's page for the typed tenant and app with the app's own
    // redirect, and a closed page leaves the card's quiet note, puts no line in the outcome strip,
    // stores nothing, and leaves the model idle.
    @Test func closedLeavesQuietNote() async throws {
        let s = try Self.signIn()
        defer { try? FileManager.default.removeItem(at: s.dir) }
        var opened: [URL] = []
        let stored = await s.model.signInToTeams(tenant: " tenant-1 ", clientID: "client-1") { page in
            opened.append(page)
            return nil
        }
        #expect(!stored)
        let page = try #require(opened.first)
        #expect(opened.count == 1)
        #expect(page.host == "login.microsoftonline.com")
        #expect(page.path == "/tenant-1/oauth2/v2.0/authorize")
        let query = URLComponents(url: page, resolvingAgainstBaseURL: false)?.queryItems ?? []
        #expect(query.first { $0.name == "redirect_uri" }?.value == "msauth.com.dcadolph.whotoask://auth")
        #expect(query.first { $0.name == "client_id" }?.value == "client-1")
        #expect(query.first { $0.name == "code_challenge_method" }?.value == "S256")
        #expect(s.model.teamsTrouble == .closed)
        #expect(s.model.teamsTrouble?.warns == false)
        #expect(s.model.lines.isEmpty)
        #expect(s.model.busy == nil)
        #expect(s.secrets.values.isEmpty)
        #expect(!s.model.teamsSignedIn)
    }

    // Test 1 to 4: An answer the app did not ask for, Microsoft's refusal, and an answer with no
    // code each leave the card's note for what happened, put no line in the outcome strip, and
    // store nothing. None of them reaches the token endpoint, so the host log stays empty.
    @Test(arguments: [
        ("forged state", TeamsTrouble.other("The answer was not for this sign-in, so WhoToAsk set it aside. Try again.")),
        ("no state", .other("The answer was not for this sign-in, so WhoToAsk set it aside. Try again.")),
        ("refused", .consent("access_denied AADSTS65004")),
        ("no code", .other("Microsoft answered without a sign-in code. Try again.")),
    ])
    func refusedAnswer(_ kind: String, _ want: TeamsTrouble) async throws {
        let s = try Self.signIn()
        defer { try? FileManager.default.removeItem(at: s.dir) }
        let stored = await s.model.signInToTeams(tenant: "tenant-1", clientID: "client-1") { page in
            let state = Self.state(page)
            switch kind {
            case "forged state": return Self.answer(["code": "code-1", "state": "forged"])
            case "no state": return Self.answer(["code": "code-1"])
            case "refused":
                return Self.answer(["state": state, "error": "access_denied",
                                    "error_description": "AADSTS65004: User declined to consent. Trace ID: 1"])
            default: return Self.answer(["state": state])
            }
        }
        #expect(!stored)
        #expect(s.model.teamsTrouble == want)
        #expect(s.model.lines.isEmpty)
        #expect(s.secrets.values.isEmpty)
        #expect(!s.model.teamsSignedIn)
        #expect(s.model.status?.hosts.isEmpty == true)
    }

    // Test 5: A tenant that would rewrite Microsoft's address is refused before any page opens,
    // and the note says to check the tenant ID.
    @Test func badTenantOpensNothing() async throws {
        let s = try Self.signIn()
        defer { try? FileManager.default.removeItem(at: s.dir) }
        var opened = false
        let stored = await s.model.signInToTeams(tenant: "tenant-1/../evil", clientID: "client-1") { _ in
            opened = true
            return nil
        }
        #expect(!stored)
        #expect(!opened)
        #expect(s.model.teamsTrouble == .tenant)
        #expect(s.model.lines.isEmpty)
    }

    // Test 6: A field left empty signs in with the value stored for it, and a typed value wins over
    // a stored one.
    @Test func storedFillsEmptyField() async throws {
        let s = try Self.signIn([SecretName.teamsTenant: "stored-tenant", SecretName.teamsClientID: "stored-client"])
        defer { try? FileManager.default.removeItem(at: s.dir) }
        var opened: [URL] = []
        await s.model.signInToTeams(tenant: "  ", clientID: "typed-client") { page in
            opened.append(page)
            return nil
        }
        let page = try #require(opened.first)
        #expect(page.path == "/stored-tenant/oauth2/v2.0/authorize")
        let query = URLComponents(url: page, resolvingAgainstBaseURL: false)?.queryItems ?? []
        #expect(query.first { $0.name == "client_id" }?.value == "typed-client")
    }

    // guid is a client ID of the right shape.
    static let guid = "0f1e2d3c-4b5a-6978-8796-a5b4c3d2e1f0"

    // Test 7: Sign In is enabled once each field is typed or stored with the right shape: a client
    // ID of 36 hex digits and dashes, and a tenant of that shape or a domain. Spaces, a half-typed
    // ID, and a word with no dot are not enough.
    @Test func canSignIn() throws {
        let none = try Self.signIn()
        defer { try? FileManager.default.removeItem(at: none.dir) }
        let tenant = SecretName.teamsTenant, client = SecretName.teamsClientID
        #expect(!none.model.canSignInToTeams(typed: [:]))
        #expect(!none.model.canSignInToTeams(typed: [tenant: "contoso.com"]))
        #expect(!none.model.canSignInToTeams(typed: [tenant: "contoso.com", client: "  "]))
        #expect(!none.model.canSignInToTeams(typed: [tenant: "t", client: "c"]))
        #expect(!none.model.canSignInToTeams(typed: [tenant: "contoso.com", client: "0f1e2d3c"]))
        #expect(!none.model.canSignInToTeams(typed: [tenant: "contoso", client: Self.guid]))
        #expect(none.model.canSignInToTeams(typed: [tenant: "contoso.com", client: Self.guid]))
        #expect(none.model.canSignInToTeams(typed: [tenant: Self.guid.uppercased(), client: Self.guid]))
        let half = try Self.signIn([client: Self.guid])
        defer { try? FileManager.default.removeItem(at: half.dir) }
        #expect(!half.model.canSignInToTeams(typed: [:]))
        #expect(half.model.canSignInToTeams(typed: [tenant: "contoso.onmicrosoft.com"]))
        let stale = try Self.signIn([tenant: "contoso.com", client: "0f1e"])
        defer { try? FileManager.default.removeItem(at: stale.dir) }
        #expect(!stale.model.canSignInToTeams(typed: [:]))
        #expect(stale.model.state(of: SourceCard.pick("Microsoft Teams")) == .notSetUp)
    }

    // Test 7b: A field with the wrong shape gets a short hint, and an empty field or a good value
    // gets none.
    @Test(arguments: [
        (SecretName.teamsTenant, "", nil as String?),
        (SecretName.teamsTenant, "contoso.onmicrosoft.com", nil),
        (SecretName.teamsTenant, " contoso.com ", nil),
        (SecretName.teamsTenant, guid, nil),
        (SecretName.teamsTenant, "contoso", "Use a domain or the 36-character ID."),
        (SecretName.teamsTenant, "contoso/x.com", "Use a domain or the 36-character ID."),
        (SecretName.teamsTenant, "contoso.", "Use a domain or the 36-character ID."),
        (SecretName.teamsClientID, guid, nil),
        (SecretName.teamsClientID, "  ", nil),
        (SecretName.teamsClientID, "0f1e2d3c", "Use the 36-character ID on the Overview page."),
        (SecretName.teamsClientID, guid + "0", "Use the 36-character ID on the Overview page."),
        (SecretName.teamsClientID, "contoso.com", "Use the 36-character ID on the Overview page."),
        (SecretName.slackToken, "anything", nil),
    ])
    func shapeHints(_ name: String, _ value: String, _ want: String?) {
        #expect(TeamsSetup.hint(name, value) == want)
    }

    // Test 7c: A read of Teams Microsoft refused for its sign-in asks for a sign-in again when it
    // came after the stored sign-in was made, or when no time is known, and not when the sign-in
    // was made after it, for another source, or for an error that is not a refused sign-in.
    @Test func refusedSignIn() throws {
        let refused = "source rejected the request: Microsoft refused the Teams sign-in (invalid_grant AADSTS700082). "
            + "Sign in again with whotoask connect teams, or with Sign In on the Microsoft Teams card"
        func scope(_ source: String, _ error: String?, at: String?) -> IndexScope {
            IndexScope(source: source, scope: source, ranAt: nil, ageSeconds: 0, attemptedAt: at, error: error, found: nil)
        }
        let before = try #require(IndexFooter.date("2026-12-07T09:00:00Z"))
        let after = try #require(IndexFooter.date("2026-12-07T11:00:00Z"))
        let read = [scope("teams", refused, at: "2026-12-07T10:00:00Z")]
        #expect(SettingsModel.teamsSignInRefused(read, signedInAt: nil))
        #expect(SettingsModel.teamsSignInRefused(read, signedInAt: before))
        #expect(!SettingsModel.teamsSignInRefused(read, signedInAt: after))
        #expect(!SettingsModel.teamsSignInRefused([scope("slack", refused, at: "2026-12-07T10:00:00Z")], signedInAt: nil))
        #expect(!SettingsModel.teamsSignInRefused([scope("teams", "dial tcp: no such host", at: "2026-12-07T10:00:00Z")],
                                                  signedInAt: nil))
        #expect(!SettingsModel.teamsSignInRefused([scope("teams", nil, at: "2026-12-07T10:00:00Z")], signedInAt: nil))
    }

    // Test 7d: Cancel closes the sign-in page while it shows, the sign-in ends with no note and
    // nothing stored, and the model is idle again.
    @Test func cancelClosesThePage() async throws {
        let s = try Self.signIn()
        defer { try? FileManager.default.removeItem(at: s.dir) }
        var waiting: CheckedContinuation<URL?, Never>?
        var stopped = 0
        let run = Task {
            await s.model.signInToTeams(tenant: "contoso.com", clientID: Self.guid, authenticate: { _ in
                await withCheckedContinuation { waiting = $0 }
            }, stop: {
                stopped += 1
                waiting?.resume(returning: nil)
                waiting = nil
            })
        }
        for _ in 0..<200 where waiting == nil {
            try await Task.sleep(for: .milliseconds(10))
        }
        #expect(waiting != nil)
        #expect(s.model.signingInToTeams)
        #expect(s.model.canCancel)
        s.model.cancel()
        let stored = await run.value
        #expect(!stored)
        #expect(stopped == 1)
        #expect(s.model.teamsTrouble == nil)
        #expect(s.model.busy == nil)
        #expect(!s.model.signingInToTeams)
        #expect(s.secrets.values.isEmpty)
    }

    // Test 7e: A Teams read refused for its sign-in makes the stored sign-in need another, in the
    // list and on the card, until a sign-in made after that read is stored. Reset forgets when the
    // sign-in was made.
    @Test func refusedReadNeedsSignIn() async throws {
        #expect(SettingsModel.resetKeys.contains(SettingsModel.teamsSignedInKey))
        let teams = SourceCard.pick("Microsoft Teams")
        for (signedAt, want) in [(nil as String?, true), ("2026-12-07T09:00:00Z", true), ("2026-12-07T11:00:00Z", false)] {
            let dir = tempDir("whotoask-data")
            defer { try? FileManager.default.removeItem(at: dir) }
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            try refusedRead.write(to: dir.appendingPathComponent("refresh.json"), atomically: true, encoding: .utf8)
            let defaults = try #require(UserDefaults(suiteName: "whotoask-test-\(UUID().uuidString)"))
            if let signedAt {
                defaults.set(IndexFooter.date(signedAt), forKey: SettingsModel.teamsSignedInKey)
            }
            let secrets = MemorySecrets()
            secrets.values = [SecretName.teamsTenant: "contoso.com", SecretName.teamsClientID: Self.guid,
                              SecretName.teamsRefreshToken: "r"]
            let core = CoreMemorySecrets(secrets)
            let model = SettingsModel(dir: dir, open: { try Core.open(dir: dir, key: "", secrets: core) },
                                      secrets: secrets, places: MemoryPlaces(), defaults: defaults)
            await model.loadStatus()
            #expect(model.teamsSignInRefused == want, "signed in at \(signedAt ?? "no time")")
            #expect(model.state(of: teams) == (want ? .needs("Needs sign-in") : .setUp))
            await model.signOutOfTeams()
            #expect(!model.teamsSignInRefused)
            #expect(model.state(of: teams) == .needs("Needs sign-in"))
        }
    }

    // Test 8: Sign Out deletes the stored sign-in and keeps the tenant and client ID, so the card
    // reads not signed in and not set up, and Index Now no longer reads Teams.
    @Test func signOut() async throws {
        let s = try Self.signIn([SecretName.teamsTenant: "t", SecretName.teamsClientID: "c",
                                 SecretName.teamsRefreshToken: "r"])
        defer { try? FileManager.default.removeItem(at: s.dir) }
        #expect(s.model.teamsSignedIn)
        await s.model.signOutOfTeams()
        #expect(!s.model.teamsSignedIn)
        #expect(s.secrets.values == [SecretName.teamsTenant: "t", SecretName.teamsClientID: "c"])
        #expect(s.model.saved == [SecretName.teamsTenant, SecretName.teamsClientID])
        #expect(IndexJob.forTokens(Scopes()) { s.model.has($0) }.isEmpty)
    }

    // Test 9: The core's Secrets stores what the core hands it in the store it wraps, refuses a
    // write with no name rather than storing one under an empty name, and passes on a store's
    // refusal.
    @Test func coreSecretsStore() throws {
        let secrets = MemorySecrets()
        let core = CoreMemorySecrets(secrets)
        try core.set(SecretName.teamsRefreshToken, value: "r-1")
        #expect(secrets.values == [SecretName.teamsRefreshToken: "r-1"])
        #expect(core.get(SecretName.teamsRefreshToken) == "r-1")
        #expect(throws: KeychainError.self) { try core.set(nil, value: "x") }
        #expect(throws: KeychainError.self) { try CoreMemorySecrets(RefusingSecrets()).set("n", value: "v") }
    }

    // sentences are the core's sentences for a Teams sign-in that did not go through, as Settings
    // words them, each with the note it picks. The core writes them in TeamsSignInStart and
    // TeamsSignInFinish from the graph package's errors, and realSentences checks that the core
    // still says the ones a test can reach word for word.
    static let sentences: [(String, TeamsTrouble)] = [
        ("The Teams sign-in could not start: tenant must be a directory id or domain.", .tenant),
        ("The Teams sign-in could not start: client id must be the application id.", .clientID),
        ("The Teams sign-in could not start: graph: sign-in refused: redirect required.",
         .other("Something stopped the sign-in. Try again.")),
        ("The Teams sign-in did not finish: no sign-in was waiting, so sign in again.",
         .other("WhoToAsk lost track of this sign-in. Try again.")),
        ("The Teams sign-in did not finish: the answer did not come back to WhoToAsk.",
         .other("Microsoft's answer did not come back to WhoToAsk. Try again.")),
        ("The Teams sign-in did not finish: the answer did not carry this sign-in's state.",
         .other("The answer was not for this sign-in, so WhoToAsk set it aside. Try again.")),
        ("The Teams sign-in did not finish: the answer carried no code.",
         .other("Microsoft answered without a sign-in code. Try again.")),
        ("The Teams sign-in did not finish: Microsoft sent no refresh token.", .noRefresh),
        ("Microsoft refused the Teams sign-in (access_denied AADSTS65004).", .consent("access_denied AADSTS65004")),
        ("Microsoft refused the Teams sign-in (consent_required AADSTS65001).", .consent("consent_required AADSTS65001")),
        ("Microsoft refused the Teams sign-in (invalid_grant AADSTS65001).", .consent("invalid_grant AADSTS65001")),
        ("Microsoft refused the Teams sign-in (invalid_client AADSTS7000218).", .platform("invalid_client AADSTS7000218")),
        ("Microsoft refused the Teams sign-in (invalid_grant AADSTS70008).", .refused("invalid_grant AADSTS70008")),
        ("Microsoft refused the Teams sign-in (unexpected status 503).",
         .other("Microsoft's sign-in service did not answer as expected. Try again in a few minutes.")),
        ("Microsoft refused the Teams sign-in (decode token response: unexpected EOF).",
         .other("Microsoft's sign-in service did not answer as expected. Try again in a few minutes.")),
        ("Microsoft refused the Teams sign-in (no access token in the response).",
         .other("Microsoft's sign-in service did not answer as expected. Try again in a few minutes.")),
        ("The Teams sign-in did not finish: Post \"https://login.microsoftonline.com/t/oauth2/v2.0/token\": "
            + "dial tcp: lookup login.microsoftonline.com: no such host.",
         .other("WhoToAsk could not reach Microsoft. Check the network and try again.")),
        ("The Teams sign-in did not finish: Post \"https://login.microsoftonline.com/t/oauth2/v2.0/token\": "
            + "context deadline exceeded (Client.Timeout exceeded while awaiting headers).",
         .other("WhoToAsk could not reach Microsoft. Check the network and try again.")),
        ("The Teams sign-in could not be stored under WHOTOASK_TEAMS_TENANT: Keychain refused (access_denied).",
         .other("Microsoft signed you in, but the Keychain would not keep the sign-in. Try again.")),
        ("The Microsoft sign-in page did not open. Try Sign In again.",
         .other("The sign-in page did not open. Try again.")),
        ("The operation couldn't be completed. (com.apple.AuthenticationServices.WebAuthenticationSession error 2.)",
         .other("The sign-in page could not be shown. Try again.")),
    ]

    // Test 10: Each of the core's sentences picks its note: a title, a plain detail that says what
    // to do and never repeats the title or shows Go or system text, the orange glyph for all but a
    // closed sign-in, and Copy Details when the fix is the admin's.
    @Test func troubleTable() {
        let raw = ["did not finish", "graph:", "dial tcp", "Post \"", "com.apple", "OSStatus", "Client.Timeout",
                   "WHOTOASK_", "decode", "status 503", "EOF", "Keychain refused"]
        for (sentence, want) in Self.sentences {
            let trouble = TeamsTrouble(describing: sentence)
            #expect(trouble == want, "\(sentence)")
            #expect(trouble.forAdmin == (trouble.code != nil || trouble == .noRefresh), "\(sentence)")
            #expect(trouble.warns)
            #expect(!trouble.title.isEmpty && !trouble.detail.isEmpty)
            for text in raw {
                #expect(!trouble.detail.contains(text), "\(text) in the note for \(sentence)")
            }
        }
        #expect(TeamsTrouble.consent("x").forAdmin && TeamsTrouble.platform("x").forAdmin)
        #expect(TeamsTrouble.closed.forAdmin && TeamsTrouble.noRefresh.forAdmin)
        #expect(!TeamsTrouble.tenant.forAdmin && !TeamsTrouble.other("x").forAdmin)
        #expect(!TeamsTrouble.closed.warns)
        #expect(TeamsTrouble.closed.detail.hasPrefix("The sign-in closed before Microsoft answered."))
        #expect(!TeamsTrouble.closed.detail.contains("did not finish"))
        // Notes name only what the card shows.
        #expect(TeamsTrouble.tenant.title == "Check the Tenant ID")
        #expect(TeamsTrouble.clientID.title == "Check the Client ID")
        for trouble in [TeamsTrouble.closed, .consent("x"), .platform("x"), .noRefresh, .tenant, .clientID,
                        .refused("x"), .other("x")] {
            for hidden in ["Directory (tenant) ID", "Application (client) ID"] {
                #expect(!trouble.title.contains(hidden) && !trouble.detail.contains(hidden))
            }
        }
        let closed = TeamsSetup.details(.closed, tenant: "t-1", clientID: "c-1", redirect: Core.teamsRedirect.absoluteString)
        for text in ["AADSTS50011", "msauth.com.dcadolph.whotoask://auth", "Mobile and desktop applications",
                     "AADSTS65001", "Grant admin consent", "Directory (tenant) ID: t-1"] {
            #expect(closed.contains(text), "\(text) in \(closed)")
        }
        let none = TeamsSetup.details(.noRefresh, tenant: "t-1", clientID: "c-1", redirect: Core.teamsRedirect.absoluteString)
        #expect(none.contains("offline_access"))
        #expect(TeamsTrouble.consent("access_denied AADSTS65004").title == "Microsoft did not grant access")
        #expect(TeamsTrouble.closed.title == "Sign-in did not finish")
        #expect(TeamsTrouble.refused("invalid_grant AADSTS70008").detail.contains("invalid_grant AADSTS70008"))
        let details = TeamsSetup.details(.consent("access_denied AADSTS65004"), tenant: "t-1", clientID: "c-1",
                                         redirect: Core.teamsRedirect.absoluteString)
        for text in ["access_denied AADSTS65004", "Directory (tenant) ID: t-1", "Application (client) ID: c-1",
                     "Grant admin consent"] {
            #expect(details.contains(text), "\(text) in \(details)")
        }
    }

    // Test 11: The core says the sentences the table reads word for word, for every one a test
    // can reach without Microsoft.
    @Test func realSentences() async throws {
        let dir = tempDir("whotoask-data")
        defer { try? FileManager.default.removeItem(at: dir) }
        let core = try Core.open(dir: dir, key: "", secrets: CoreMemorySecrets(MemorySecrets()))
        let table = Dictionary(uniqueKeysWithValues: Self.sentences.map { ($0.0, $0.1) })
        func said(_ body: () async throws -> Void) async -> String {
            do {
                try await body()
                return "no error"
            } catch {
                return SearchModel.describe(error)
            }
        }
        func answer(_ page: URL, _ query: [String: String], to base: URL = Core.teamsRedirect) -> URL {
            var parts = URLComponents(url: base, resolvingAgainstBaseURL: false)!
            parts.queryItems = query.merging(["state": Self.state(page)]) { a, _ in a }
                .sorted { $0.key < $1.key }.map { URLQueryItem(name: $0.key, value: $0.value) }
            return parts.url!
        }
        var reached: [String] = []
        reached.append(await said { _ = try await core.teamsSignInStart(tenant: "a/b", clientID: "c") })
        reached.append(await said { _ = try await core.teamsSignInStart(tenant: "t", clientID: "c d") })
        reached.append(await said { try await core.teamsSignInFinish(Core.teamsRedirect) })
        for query in [["error": "access_denied", "error_description": "AADSTS65004: User declined."],
                      ["error": "invalid_client", "error_description": "AADSTS7000218: Needs a secret."],
                      ["error": "invalid_grant", "error_description": "AADSTS70008: Expired."],
                      [:], ["state": "forged", "code": "c"]] {
            let page = try await core.teamsSignInStart(tenant: "t", clientID: "c")
            reached.append(await said { try await core.teamsSignInFinish(answer(page, query)) })
        }
        let page = try await core.teamsSignInStart(tenant: "t", clientID: "c")
        reached.append(await said {
            try await core.teamsSignInFinish(answer(page, ["code": "c"], to: URL(string: "https://example.com/auth")!))
        })
        #expect(reached.count == 9)
        for sentence in reached {
            #expect(table[sentence] != nil, "the core said \(sentence), which the table does not hold")
        }
    }

    // Test 12: The request a person copies for their admin names the Mac app's redirect URI and
    // every permission the core's sign-in asks for, read from the core's own source, and the two
    // IDs by the names the registration's Overview page and the card give them.
    @Test func requestHoldsRegistration() throws {
        let request = TeamsSetup.request(redirect: Core.teamsRedirect.absoluteString)
        #expect(Core.teamsRedirect.absoluteString == "msauth.com.dcadolph.whotoask://auth")
        #expect(request.contains("\n    msauth.com.dcadolph.whotoask://auth\n"))
        let file = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .deletingLastPathComponent().appendingPathComponent("internal/graph/auth.go")
        let source = try String(contentsOf: file, encoding: .utf8)
        let start = try #require(source.range(of: "const Scopes = "))
        let end = try #require(source.range(of: "\n\n", range: start.upperBound..<source.endIndex))
        let scopes = source[start.upperBound..<end.lowerBound]
            .replacingOccurrences(of: "\"", with: " ").replacingOccurrences(of: "+", with: " ")
            .split(whereSeparator: \.isWhitespace).map(String.init)
        #expect(scopes.count == 6, "\(scopes)")
        #expect(scopes == TeamsSetup.permissions)
        for scope in scopes {
            #expect(request.contains("\n    \(scope)\n"), "\(scope) is not on a line of its own")
        }
        #expect(request.contains("Add these \(["", "one", "two", "three", "four", "five", "six"][scopes.count]):"))
        #expect(request.contains("User.Read") && request.contains("User.ReadBasic.All"))
        #expect(request.contains("the names and basic profiles of people in the directory"))
        for text in ["Application (client) ID, which WhoToAsk calls Client ID",
                     "Directory (tenant) ID, which WhoToAsk calls Tenant ID",
                     "Mobile and desktop applications", "Grant admin consent", "http://localhost"] {
            #expect(request.contains(text), "\(text)")
        }
        #expect(!request.contains("\u{2014}") && !request.contains(";"))
    }

    // Test 13: The card's two IDs save as typed, trimmed, a blank one is forgotten, the model
    // shows them and nothing else, and no other name can be written this way.
    @Test func idsSaveAsTyped() async throws {
        let s = try Self.signIn([SecretName.slackToken: "xoxb"])
        defer { try? FileManager.default.removeItem(at: s.dir) }
        let teams = SourceCard.pick("Microsoft Teams")
        func state() -> CardState { teams.state(saved: s.model.saved, placed: [], scopes: Scopes()) }
        #expect(s.model.teamsIDs.isEmpty)
        s.model.setTeamsID(SecretName.teamsTenant, "  contoso.onmicrosoft.com ")
        #expect(s.secrets.values[SecretName.teamsTenant] == "contoso.onmicrosoft.com")
        #expect(s.model.teamsIDs == [SecretName.teamsTenant: "contoso.onmicrosoft.com"])
        #expect(state() == .notSetUp)
        s.model.setTeamsID(SecretName.teamsClientID, Self.guid)
        #expect(s.model.saved == [SecretName.slackToken, SecretName.teamsTenant, SecretName.teamsClientID])
        #expect(state() == .needs("Needs sign-in"))
        #expect(s.model.canSignInToTeams(typed: [:]))
        s.model.setTeamsID(SecretName.teamsClientID, "   ")
        #expect(s.secrets.values[SecretName.teamsClientID] == nil)
        #expect(s.model.teamsIDs[SecretName.teamsClientID] == nil)
        #expect(state() == .notSetUp)
        s.model.setTeamsID(SecretName.slackToken, "stolen")
        s.model.setTeamsID(SecretName.teamsRefreshToken, "forged")
        #expect(s.secrets.values == [SecretName.slackToken: "xoxb", SecretName.teamsTenant: "contoso.onmicrosoft.com"])
        #expect(!s.model.teamsIDs.keys.contains(SecretName.slackToken))
        let again = try Self.signIn(s.secrets.values)
        defer { try? FileManager.default.removeItem(at: again.dir) }
        #expect(again.model.teamsIDs == [SecretName.teamsTenant: "contoso.onmicrosoft.com"])
        // Editing an ID clears a note about an ID, and keeps any other.
        await s.model.signInToTeams(tenant: "a/b", clientID: Self.guid) { _ in nil }
        #expect(s.model.teamsTrouble == .tenant)
        s.model.setTeamsID(SecretName.teamsTenant, "contoso.com")
        #expect(s.model.teamsTrouble == nil)
        await s.model.signInToTeams(tenant: "contoso.com", clientID: Self.guid) { _ in nil }
        #expect(s.model.teamsTrouble == .closed)
        s.model.setTeamsID(SecretName.teamsTenant, "contoso.org")
        #expect(s.model.teamsTrouble == .closed)
    }
}
