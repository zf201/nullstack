import { lazy, LocationProvider, Route, Router, useLocation } from "preact-iso";
import type { ComponentChildren } from "preact";
import { useEffect, useState } from "preact/hooks";
import { AppShell } from "./layouts/AppShell";
import { useSignOut } from "./features/account/useSignOut";
import { AuthPage } from "./layouts/AuthPage";
import { LoadError } from "./layouts/LoadError";
import { appName } from "./lib/app";
import { afterGoingBack } from "./lib/back";
import { pageInApp } from "./lib/links";
import { useSession } from "./lib/session";
import { texts } from "./lib/texts";
import { nav } from "./nav";
import { CustomerPage } from "./pages/CustomerPage";
import { CustomersPage } from "./pages/CustomersPage";
import { NotFoundPage } from "./pages/NotFoundPage";
import { ProfilePage } from "./pages/ProfilePage";
import { SignInPage } from "./pages/SignInPage";
import { SignUpPage } from "./pages/SignUpPage";
import { Icon } from "./ui/Icon";

// The build leaves out what is only for development.
const Components = import.meta.env.DEV ? lazy(() => import("./pages/dev/ComponentsPage").then((page) => page.ComponentsPage)) : NotFoundPage;
// What "/" shows. For a first page of your own, name that page in the Route of "/".
const Start = import.meta.env.DEV ? lazy(() => import("./pages/dev/StartPage").then((page) => page.StartPage)) : Home;

/**
 * The whole app: a Route for each page. A new page needs a line here, above the default
 * one, and one in nav.ts if the navigation should lead to it. null make module adds
 * both. Who is not signed in sees none of these pages: see SignedIn.
 */
export function App() {
  return (
    <LocationProvider>
      <SignedIn>
        <Router>
          <Route path="/" component={Start} />
          <Route path="/customers" component={CustomersPage} />
          <Route path="/customers/:id" component={CustomerPage} />
          <Route path="/profile" component={ProfilePage} />
          <Route path="/dev/ui" component={Components} />
          <Route default component={NotFoundPage} />
        </Router>
      </SignedIn>
    </LocationProvider>
  );
}

/** The only pages for people who are not signed in. */
const signedOutPages = new Map([
  ["/sign-in", SignInPage],
  ["/sign-up", SignUpPage],
]);

/**
 * Shows the app to whoever is signed in, and leads everybody else to the sign-in, and
 * from there back to the page they wanted. Shows neither until it is known who asks.
 */
function SignedIn({ children }: { children: ComponentChildren }) {
  const { path, route } = useLocation();
  const { data: user, error, isFetching, refetch } = useSession();
  // The query forgets its error while it tries again, but the page should not blink.
  const [failure, setFailure] = useState<unknown>(null);
  if (error && error !== failure) setFailure(error);
  const { signOut } = useSignOut();
  const SignedOutPage = signedOutPages.get(path);

  const isSignedIn = Boolean(user);
  const isElsewhere = isSignedIn ? Boolean(SignedOutPage) : user === null && !SignedOutPage;
  useEffect(() => {
    if (!isElsewhere) return;
    // Later, because the code page takes its entry in the history away first. The address
    // is read then, because signing out may have changed it in the meantime.
    const timer = setTimeout(() => afterGoingBack(() => route(isSignedIn ? pageAfterSignIn() : signInFromHere(), true)));
    return () => clearTimeout(timer);
  }, [isElsewhere, isSignedIn, route]);

  if (isElsewhere) return null;
  if (user === undefined) {
    if (!failure) return <SlowLoading />;
    return (
      <AuthPage title={appName}>
        <LoadError what={texts.page} error={failure} isLoading={isFetching} onTryAgain={() => void refetch()} />
      </AuthPage>
    );
  }
  if (SignedOutPage) return <SignedOutPage />;
  if (!user) return null;
  return (
    <AppShell key={user.id} nav={nav} user={user} onSignOut={signOut}>
      {children}
    </AppShell>
  );
}

/** The page from which somebody was sent to the sign-in. Read only when it is needed, because the address changes in between. */
const pageAfterSignIn = () => pageInApp(new URLSearchParams(location.search).get("next"));

/** The sign-in that leads back to this page, unless this is the first page or endSession has set the address. */
function signInFromHere(): string {
  const wanted = location.pathname + location.search + location.hash;
  return wanted === "/" || wanted === "/sign-in" ? "/sign-in" : `/sign-in?next=${encodeURIComponent(wanted)}`;
}

/** Shows nothing at first, because a spinner for a moment is only a flicker. */
function SlowLoading() {
  const [isSlow, setIsSlow] = useState(false);
  useEffect(() => {
    const timer = setTimeout(() => setIsSlow(true), 1000);
    return () => clearTimeout(timer);
  }, []);
  return (
    <div role="status" class="grid min-h-dvh place-items-center text-ink-2">
      {isSlow && (
        <span class="flex items-center gap-2">
          <Icon name="loader-circle" spin />
          {texts.loading}
        </span>
      )}
    </div>
  );
}

/** Leads to the first page of the navigation, in production and until the app has a page of its own here. */
function Home() {
  const { route } = useLocation();
  const first = nav[0]?.href;
  useEffect(() => {
    if (first) route(first, true);
  }, [route, first]);
  return first ? null : <NotFoundPage />;
}
