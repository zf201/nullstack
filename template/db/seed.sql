-- Sample data for development, so that a new project has something to look at.
-- null dev adds it once to an empty database; null db seed adds it by hand. It never
-- runs in production or in tests. A new module adds its samples here.
--
-- Running it again changes nothing. No mail is sent, because no job is saved.

-- Sign in with this address: null dev prints the mail with the code.
INSERT INTO users (name, email) VALUES ('Dev', 'dev@example.com') ON CONFLICT DO NOTHING;

INSERT INTO customers (name, email, status, notes, created_at) VALUES
    ('Ana Novak', 'ana.novak@example.com', 'lead', 'Asked for an offer. Call back in the afternoon.', now()),
    ('Bor Žagar', 'bor.zagar@example.org', 'active', '', now() - interval '25 minutes'),
    ('Studio Črna Kava', 'hello@crna-kava.example.net', 'lead', 'Found us at the fair.', now() - interval '1 day'),
    ('Lucía Fernández', 'lucia@example.com', 'active', '', now() - interval '1 day 3 hours'),
    ('Šolski center Vič', 'info@vic.example.org', 'active', E'Two locations.\nInvoices go to the main office.', now() - interval '3 days'),
    ('Tom O''Brien', 'tom.obrien@example.net', 'former', 'Moved abroad.', now() - interval '4 days'),
    ('The International Association of Independent Bookbinders, Papermakers, Letterpress Printers and Friends of the Handmade Book', 'office@bookbinders.example.org', 'active', 'Their name does not fit on one line.', now() - interval '6 days'),
    ('Mizarstvo Hribar', 'delavnica@hribar.example.com', 'lead', '', now() - interval '8 days'),
    ('Jürgen Weiß', 'juergen.weiss@example.net', 'active', 'Prefers email.', now() - interval '11 days'),
    ('Nika Šuštar', 'nika@sustar.example.com', 'former', '', now() - interval '14 days'),
    ('Green Valley Farm', 'orders@greenvalley.example.net', 'active', 'Orders every second Monday.', now() - interval '18 days'),
    ('Oskar Lindqvist', 'oskar@example.org', 'lead', '', now() - interval '21 days')
ON CONFLICT DO NOTHING;
