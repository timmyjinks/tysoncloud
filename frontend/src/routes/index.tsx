import type { ReactNode } from "react";
import { createFileRoute, Link } from "@tanstack/react-router";
import { SITE_NAME, SITE_URL } from "@/lib/site";

const TITLE = "TYSONCLOUD: deploy Docker images with a domain, TLS and Postgres";
const DESCRIPTION =
  "Deploy a Docker image or GitHub repo and get a running service with a public domain, automatic TLS, managed Postgres and persistent volumes. No servers to manage.";

const JSON_LD = {
  "@context": "https://schema.org",
  "@graph": [
    { "@type": "WebSite", name: SITE_NAME, url: `${SITE_URL}/` },
    {
      "@type": "SoftwareApplication",
      name: SITE_NAME,
      url: `${SITE_URL}/`,
      description: DESCRIPTION,
      applicationCategory: "DeveloperApplication",
      operatingSystem: "Web",
      offers: { "@type": "Offer", price: "0", priceCurrency: "USD" },
    },
  ],
};

export const Route = createFileRoute("/")({
  ssr: true,
  head: () => ({
    meta: [
      { title: TITLE },
      { name: "description", content: DESCRIPTION },
      { property: "og:type", content: "website" },
      { property: "og:site_name", content: SITE_NAME },
      { property: "og:title", content: TITLE },
      { property: "og:description", content: DESCRIPTION },
      { property: "og:url", content: `${SITE_URL}/` },
      { property: "og:locale", content: "en_US" },
      { name: "twitter:card", content: "summary" },
      { name: "twitter:title", content: TITLE },
      { name: "twitter:description", content: DESCRIPTION },
    ],
    links: [{ rel: "canonical", href: `${SITE_URL}/` }],
    scripts: [{ type: "application/ld+json", children: JSON.stringify(JSON_LD) }],
  }),
  component: LandingPage,
});

const FEATURES = [
  {
    title: "Services",
    description: "Run any Docker image. Give it a port and environment variables.",
  },
  {
    title: "GitHub deploys",
    description:
      "Connect a repo and TYSONCLOUD builds and deploys it. Pull requests get their own preview.",
  },
  {
    title: "Domains and TLS",
    description: "Public services get a domain and a certificate. Private ones stay internal.",
  },
  {
    title: "Managed Postgres",
    description: "Create a database with its own internal hostname and storage.",
  },
  {
    title: "Persistent volumes",
    description: "Attach storage that survives redeploys.",
  },
  {
    title: "Logs",
    description: "Stream output from your services and databases as it happens.",
  },
];

const EXAMPLE_CONFIG = `[[services]]
name = "web"
image = "nginx:latest"
port = 80
domain = "shop"

[[databases]]
name = "primary"
engine = "postgres"
storage_gb = 10`;

const FAQS = [
  {
    question: "What is TYSONCLOUD?",
    answer:
      "A platform for deploying containers. You bring a Docker image or a GitHub repo, and it runs the service, gives it a domain and hosts the Postgres database beside it.",
  },
  {
    question: "How do I deploy a Docker image?",
    answer:
      "Create a project, add a service, then enter the image and the port it listens on. TYSONCLOUD pulls the image and starts it.",
  },
  {
    question: "What domain does my service get?",
    answer:
      "Pick a name and the service is served at tc-<name>.tysonjenkins.dev over HTTPS. Without a name, the service ID is used instead.",
  },
  {
    question: "Which databases are supported?",
    answer: "Postgres. Services in the same project reach it through an internal hostname.",
  },
  {
    question: "Does my data survive a redeploy?",
    answer: "Yes, if it is written to a volume attached to the service or to a database.",
  },
];

function Section({ id, title, children }: { id: string; title: string; children: ReactNode }) {
  return (
    <section aria-labelledby={id} className="mt-16">
      <h2 id={id} className="text-xl font-semibold">
        {title}
      </h2>
      {children}
    </section>
  );
}

function LandingPage() {
  return (
    <div className="mx-auto max-w-2xl px-5 leading-relaxed">
      <header className="flex items-center justify-between py-6">
        <Link to="/" className="font-semibold">
          {SITE_NAME}
        </Link>
        <Link to="/sign-in" className="underline underline-offset-4">
          Sign in
        </Link>
      </header>

      <main className="pt-14 sm:pt-20">
        <h1 className="text-3xl font-semibold tracking-tight text-balance sm:text-4xl">
          Push a Docker image, get a running service
        </h1>
        <p className="mt-4 text-lg text-[var(--color-text-muted)]">
          TYSONCLOUD runs your container or GitHub repo with a public domain, TLS, Postgres and
          persistent storage, so you have no servers to manage.
        </p>
        <Link
          to="/sign-up"
          className="mt-8 inline-block rounded-md bg-[var(--color-accent)] px-5 py-2.5 font-medium text-[var(--color-bg)] hover:bg-[var(--color-accent-hover)]"
        >
          Start deploying
        </Link>

        <Section id="features" title="What you get">
          <ul className="mt-4 space-y-3">
            {FEATURES.map(({ title, description }) => (
              <li key={title} className="text-[var(--color-text-muted)]">
                <strong className="font-medium text-[var(--color-text)]">{title}.</strong>{" "}
                {description}
              </li>
            ))}
          </ul>
        </Section>

        <Section id="config" title="Config as code">
          <p className="mt-4 text-[var(--color-text-muted)]">
            Describe services, databases and volumes in TOML and create them all at once. This one
            serves nginx at <code className="font-mono text-sm">tc-shop.tysonjenkins.dev</code>{" "}
            with a Postgres database.
          </p>
          <pre
            tabIndex={0}
            aria-label="Example TOML config"
            className="mt-4 overflow-x-auto border-y border-[var(--color-border)] py-4 font-mono text-sm"
          >
            <code>{EXAMPLE_CONFIG}</code>
          </pre>
        </Section>

        <Section id="faq" title="Questions">
          {FAQS.map(({ question, answer }) => (
            <div key={question} className="mt-6">
              <h3 className="font-medium">{question}</h3>
              <p className="mt-1 text-[var(--color-text-muted)]">{answer}</p>
            </div>
          ))}
        </Section>
      </main>

      <footer className="mt-20 border-t border-[var(--color-border)] py-6 text-sm text-[var(--color-text-faint)]">
        © 2026 {SITE_NAME}
      </footer>
    </div>
  );
}
