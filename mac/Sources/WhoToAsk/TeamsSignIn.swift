import AppKit
import AuthenticationServices
import WhoToAskKit

// TeamsSignIn shows Microsoft's sign-in page in an authentication session over the settings
// window, between the core's TeamsSignInStart and TeamsSignInFinish. The session catches the
// page's answer by the redirect's scheme, so the app runs no listener and declares no URL type.
@MainActor
final class TeamsSignIn: NSObject, ASWebAuthenticationPresentationContextProviding {
    // session is the sign-in showing now, kept until it ends.
    private var session: ASWebAuthenticationSession?
    // finish answers the sign-in showing now, nil when none is.
    private var finish: ((Result<URL?, Error>) -> Void)?

    // authenticate shows the sign-in page at page and returns the address it sent the browser
    // back to, or nil when the sign-in closed first: the person closed the page, canceled the alert
    // asking to use it, or pressed Cancel. Any other failure throws.
    func authenticate(_ page: URL) async throws -> URL? {
        guard let scheme = Core.teamsRedirect.scheme else { return nil }
        cancel()
        return try await withCheckedThrowingContinuation { cont in
            var resumed = false
            let finish: (Result<URL?, Error>) -> Void = { result in
                guard !resumed else { return }
                resumed = true
                self.finish = nil
                cont.resume(with: result)
            }
            self.finish = finish
            let session = ASWebAuthenticationSession(url: page, callback: .customScheme(scheme)) { back, error in
                DispatchQueue.main.async {
                    MainActor.assumeIsolated {
                        self.session = nil
                        if let error = error as? ASWebAuthenticationSessionError, error.code == .canceledLogin {
                            finish(.success(nil))
                        } else if let error {
                            finish(.failure(error))
                        } else {
                            finish(.success(back))
                        }
                    }
                }
            }
            session.presentationContextProvider = self
            self.session = session
            if !session.start() {
                self.session = nil
                finish(.failure(TeamsSignInError.notStarted))
            }
        }
    }

    // cancel closes the sign-in showing now, which answers it as closed. The session does not
    // call back once canceled, so the answer is given here.
    func cancel() {
        session?.cancel()
        session = nil
        finish?(.success(nil))
    }

    // presentationAnchor is the settings window, where the sign-in page shows.
    nonisolated func presentationAnchor(for session: ASWebAuthenticationSession) -> ASPresentationAnchor {
        MainActor.assumeIsolated {
            SettingsWindow.window ?? NSApp.keyWindow ?? ASPresentationAnchor()
        }
    }
}

// TeamsSignInError is a sign-in page that could not be shown.
enum TeamsSignInError: Error, LocalizedError {
    // notStarted means macOS would not show the sign-in page.
    case notStarted

    // errorDescription is what Settings shows.
    var errorDescription: String? {
        switch self {
        case .notStarted:
            return "The Microsoft sign-in page did not open. Try Sign In again."
        }
    }
}
