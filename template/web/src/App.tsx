import { LocationProvider, Route, Router, useLocation } from "preact-iso";
import { useEffect } from "preact/hooks";
import { CustomersPage } from "./pages/CustomersPage";
import { NotFoundPage } from "./pages/NotFoundPage";

export function App() {
  return (
    <LocationProvider>
      <Router>
        <Route path="/" component={Home} />
        <Route path="/customers" component={CustomersPage} />
        <Route default component={NotFoundPage} />
      </Router>
    </LocationProvider>
  );
}

/** Leads to the first page, until the app has a page of its own here. */
function Home() {
  const { route } = useLocation();
  useEffect(() => route("/customers", true), [route]);
  return null;
}
