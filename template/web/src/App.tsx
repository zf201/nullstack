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
const Start = import.meta.env.DEV ? lazy(() => import("./pages/dev/StartPage").then((page) => page.StartPage)) : Home;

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

  let other: string | undefined;
  if (user && SignedOutPage) other = pageInApp(new URLSearchParams(location.search).get("next"));
  if (user === null && !SignedOutPage) {
    const wanted = location.pathname + location.search + location.hash;
    other = wanted === "/" ? "/sign-in" : `/sign-in?next=${encodeURIComponent(wanted)}`;
  }
  useEffect(() => {
    if (!other) return;
    // Later, because the code page takes its entry in the history away first.
    const timer = setTimeout(() => afterGoingBack(() => route(other, true)));
    return () => clearTimeout(timer);
  }, [other, route]);

  if (other) return null;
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
