import { lazy, LocationProvider, Route, Router, useLocation } from "preact-iso";
import { useEffect } from "preact/hooks";
import { AppShell } from "./layouts/AppShell";
import { nav } from "./nav";
import { CustomerPage } from "./pages/CustomerPage";
import { CustomersPage } from "./pages/CustomersPage";
import { NotFoundPage } from "./pages/NotFoundPage";

// In development everybody is this user, as cmd/app/auth.go says. Elsewhere nobody
// can sign in yet.
const user = import.meta.env.DEV ? { name: "Developer", email: "dev@example.com" } : undefined;

// The build leaves out what is only for development.
const Components = import.meta.env.DEV ? lazy(() => import("./pages/dev/ComponentsPage").then((page) => page.ComponentsPage)) : NotFoundPage;
const Start = import.meta.env.DEV ? lazy(() => import("./pages/dev/StartPage").then((page) => page.StartPage)) : Home;

export function App() {
  return (
    <LocationProvider>
      <AppShell nav={nav} user={user}>
        <Router>
          <Route path="/" component={Start} />
          <Route path="/customers" component={CustomersPage} />
          <Route path="/customers/:id" component={CustomerPage} />
          <Route path="/dev/ui" component={Components} />
          <Route default component={NotFoundPage} />
        </Router>
      </AppShell>
    </LocationProvider>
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
