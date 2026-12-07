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
    // redirect, and a canceled page says nothing, stores nothing, and leaves the model idle.
    @Test func canceledSaysNothing() async throws {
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
        #expect(s.model.lines.isEmpty)
        #expect(s.model.busy == nil)
        #expect(s.secrets.values.isEmpty)
        #expect(!s.model.teamsSignedIn)
    }

    // Test 1 to 4: An answer the app did not ask for, Microsoft's refusal, and an answer with no
    // code each show the core's sentence and store nothing. None of them reaches the token
    // endpoint, so the host log stays empty.
    @Test(arguments: [
        ("forged state", "The Teams sign-in did not finish: the answer did not carry this sign-in's state."),
        ("no state", "The Teams sign-in did not finish: the answer did not carry this sign-in's state."),
        ("refused", "Microsoft refused the Teams sign-in (access_denied AADSTS65004)."),
        ("no code", "The Teams sign-in did not finish: the answer carried no code."),
    ])
    func refusedAnswer(_ kind: String, _ want: String) async throws {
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
        #expect(s.model.lines == [want])
        #expect(s.secrets.values.isEmpty)
        #expect(!s.model.teamsSignedIn)
        #expect(s.model.status?.hosts.isEmpty == true)
    }

    // Test 5: A tenant that would rewrite Microsoft's address is refused before any page opens.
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
        #expect(s.model.lines == ["The Teams sign-in could not start: tenant must be a directory id or domain."])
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

    // Test 7: Sign In is enabled once each field is typed or stored, and not for spaces.
    @Test func canSignIn() throws {
        let none = try Self.signIn()
        defer { try? FileManager.default.removeItem(at: none.dir) }
        #expect(!none.model.canSignInToTeams(typed: [:]))
        #expect(!none.model.canSignInToTeams(typed: [SecretName.teamsTenant: "t"]))
        #expect(!none.model.canSignInToTeams(typed: [SecretName.teamsTenant: "t", SecretName.teamsClientID: "  "]))
        #expect(none.model.canSignInToTeams(typed: [SecretName.teamsTenant: "t", SecretName.teamsClientID: "c"]))
        let half = try Self.signIn([SecretName.teamsClientID: "c"])
        defer { try? FileManager.default.removeItem(at: half.dir) }
        #expect(!half.model.canSignInToTeams(typed: [:]))
        #expect(half.model.canSignInToTeams(typed: [SecretName.teamsTenant: "t"]))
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
}
