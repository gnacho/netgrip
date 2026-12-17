import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { ArrowUpRight, Package, Search, Sparkles, Trash2, TriangleAlert } from "lucide-react";
import { api } from "../api";
import type { OptionalPackage, PkgResult, PkgSearch } from "../types";
import { Banner, Button, Card, ConfirmDialog, EmptyState, Input, Pill, SkeletonRows, useToast } from "../components/ui";
import { InstallProgress, useInstallJob } from "../components/wizard/common";

// Where each catalog module is configured, as a hash route. The catalog entry
// carries its module id; this is the one place that maps it to the page, so a
// "Open" button lands on the tab that turns the package on or configures it.
const MODULE_ROUTE: Record<string, string> = {
  wireguard: "#/wg",
  openvpn: "#/ovpn",
  tailscale: "#/tailscale",
  ddns: "#/ddns",
  sqm: "#/quality",
  nlbwmon: "#/quality",
  adguard: "#/protection",
  netifyd: "#/diagnostics",
  mwan3: "#/internet",
  owut: "#/system?tab=updates",
  snmp: "#/diagnostics",
  usbstorage: "#/storage",
  travelmate: "#/repeater",
};

// The hash for a package name when it is one of the catalog modules: a feed
// row only knows the package name, so it is matched through the catalog's
// package lists. Empty means "no page to open for this one".
function routeForPackage(catalog: OptionalPackage[], name: string): string {
  const hit = catalog.find((c) => c.packages.includes(name));
  return hit ? MODULE_ROUTE[hit.module] ?? "" : "";
}

/**
 * Apps and packages. Two things in one tab because they answer the same
 * question ("can I have this on the router?"):
 *
 *  - the curated catalog: a service the panel drives (SQM, DDNS, VPN, ...),
 *    installed in one click with the right init service;
 *  - the whole feed: any package, found by name, installed as-is. This one is
 *    where two rules apply, by backend: base-system packages are refused, and
 *    a package installed from here has no panel page, it is just there.
 *
 * The catalog reuses /api/packages/optional; the feed search runs on the
 * router (/api/packages/all?q=) and never ships 11k names to the browser.
 */
export function AppsPage() {
  const { t } = useTranslation();
  const { push } = useToast();
  const [catalog, setCatalog] = useState<OptionalPackage[]>();
  const [catalogBusy, setCatalogBusy] = useState<string>();
  const [query, setQuery] = useState("");
  const [search, setSearch] = useState<PkgSearch>();
  const [searching, setSearching] = useState(false);
  const [pkgBusy, setPkgBusy] = useState<string>();
  const [confirmRemove, setConfirmRemove] = useState<PkgResult>();
  const [error, setError] = useState<string>();
  const { job, running, begin } = useInstallJob();

  const loadCatalog = useCallback(() => {
    api.optionalPackages().then((r) => setCatalog(r.packages)).catch(() => setCatalog([]));
  }, []);
  useEffect(() => { loadCatalog(); }, [loadCatalog]);

  const runSearch = useCallback(async (q: string) => {
    setSearching(true);
    try {
      setSearch(await api.searchPackages(q));
    } catch (e) {
      setError(e instanceof Error ? e.message : t("apps.searchFailed"));
    } finally {
      setSearching(false);
    }
  }, [t]);

  // Debounced search: the endpoint runs apk on the router, so do not fire it
  // on every keystroke.
  useEffect(() => {
    const id = window.setTimeout(() => { void runSearch(query); }, 350);
    return () => window.clearTimeout(id);
  }, [query, runSearch]);

  const installCatalog = async (pkg: OptionalPackage) => {
    setCatalogBusy(pkg.id);
    setError(undefined);
    try {
      const res = await begin(() => api.wizardPackages([pkg.id]));
      if (res.phase === "error") {
        setError(res.error || t("apps.installFailed"));
        return;
      }
      push({ tone: "ok", text: t("apps.installed", { name: t(pkg.i18n_key + ".title") }) });
      loadCatalog();
      void runSearch(query);
    } catch (e) {
      setError(e instanceof Error ? e.message : t("apps.installFailed"));
    } finally {
      setCatalogBusy(undefined);
    }
  };

  const installPkg = async (p: PkgResult) => {
    setPkgBusy(p.name);
    setError(undefined);
    try {
      await api.installAnyPackage(p.name);
      push({ tone: "ok", text: t("apps.installed", { name: p.name }) });
      void runSearch(query);
      loadCatalog();
    } catch (e) {
      setError(e instanceof Error ? e.message : t("apps.installFailed"));
    } finally {
      setPkgBusy(undefined);
    }
  };

  const removePkg = async () => {
    const p = confirmRemove;
    if (!p) return;
    setPkgBusy(p.name);
    setError(undefined);
    try {
      await api.removeAnyPackage(p.name);
      push({ tone: "ok", text: t("apps.removed", { name: p.name }) });
      setConfirmRemove(undefined);
      void runSearch(query);
      loadCatalog();
    } catch (e) {
      setError(e instanceof Error ? e.message : t("apps.removeFailed"));
    } finally {
      setPkgBusy(undefined);
    }
  };

  // The base-system packages are hidden from the feed: they are pinned for a
  // reason and nothing here can install or remove them, so listing them is
  // noise. The catalog above is the place to see what can be added.
  const feed = useMemo(() => (search?.results ?? []).filter((p) => !p.denied), [search]);

  if (!catalog) {
    return <Card index={0} icon={Sparkles} title={t("apps.catalogTitle")}><SkeletonRows rows={3} /></Card>;
  }

  return (
    <div className="flex flex-col gap-[var(--card-gap)]">
      {running && <InstallProgress job={job} />}
      {error && <Banner tone="danger">{error}</Banner>}

      <Card index={0} icon={Sparkles} title={t("apps.catalogTitle")} help="apps">
        <p className="mb-3 text-small text-muted">{t("apps.catalogBody")}</p>
        <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-4">
          {catalog.map((pkg) => {
            const title = t(pkg.i18n_key + ".title", { defaultValue: pkg.id });
            const desc = t(pkg.i18n_key + ".desc", { defaultValue: "" });
            const unavailable = pkg.available === false && !pkg.installed;
            const route = MODULE_ROUTE[pkg.module] ?? "";
            return (
              <div key={pkg.id} className="flex flex-col gap-1.5 rounded-md border border-border/60 p-2.5">
                {/* Title and state on one line: a pill of its own forced the
                    card taller than its content and left a gap below. */}
                <div className="flex items-center gap-1.5">
                  <span aria-hidden="true"
                    className={`h-1.5 w-1.5 shrink-0 rounded-full ${pkg.installed ? "bg-ok" : unavailable ? "bg-border-strong" : "bg-warn"}`} />
                  <span className="min-w-0 flex-1 truncate text-small font-medium" title={title}>{title}</span>
                  {pkg.installed && route && (
                    <a href={route} className="inline-flex shrink-0 items-center gap-0.5 rounded-sm text-caption text-accent ring-focus hover:underline">
                      {t("apps.open")}<ArrowUpRight size={12} aria-hidden="true" />
                    </a>
                  )}
                </div>
                {/* Two lines of description at most: the long ones were what
                    stretched the row, and the rest is in the tooltip. */}
                {desc && (
                  <p className="line-clamp-2 text-caption text-muted" title={desc}>{desc}</p>
                )}
                {!pkg.installed && (
                  <Button
                    size="sm"
                    variant="secondary"
                    className="self-start"
                    loading={catalogBusy === pkg.id || running}
                    disabled={unavailable}
                    onClick={() => void installCatalog(pkg)}
                  >
                    {unavailable ? t("apps.cantInstall") : t("apps.install")}
                  </Button>
                )}
              </div>
            );
          })}
        </div>
      </Card>

      <Card index={1} icon={Package} title={t("apps.allTitle")} help="appsAll">
        <p className="mb-3 text-small text-muted">{t("apps.allBody")}</p>
        <div className="relative mb-3">
          <Search size={14} className="absolute left-2.5 top-1/2 -translate-y-1/2 text-muted" aria-hidden="true" />
          <Input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={t("apps.searchPlaceholder")}
            className="pl-8"
            aria-label={t("apps.searchPlaceholder")}
          />
        </div>
        {searching && !search ? (
          <SkeletonRows rows={3} />
        ) : feed.length === 0 ? (
          <EmptyState small title={t("apps.noResults")} body={t("apps.noResultsBody", { query })} />
        ) : (
          <>
            {search?.truncated && (
              <p className="mb-2 text-caption text-muted">
                {t("apps.truncated", { total: search?.total ?? 0, shown: feed.length })}
              </p>
            )}
            <table className="w-full text-small">
              <thead>
                <tr className="text-caption text-muted">
                  <th className="pb-1 text-left font-medium">{t("apps.colName")}</th>
                  <th className="pb-1 text-right font-medium">{t("apps.colState")}</th>
                  <th className="pb-1 text-right font-medium"><span className="sr-only">{t("apps.colAction")}</span></th>
                </tr>
              </thead>
              <tbody>
                {feed.map((p) => (
                  <tr key={p.name} className="border-t border-border/40">
                    <td className="py-1.5">
                      <span className="flex items-center gap-2">
                        <span className="font-mono text-caption">{p.name}</span>
                        {p.denied && <span className="inline-flex items-center gap-1 text-caption text-warn"><TriangleAlert size={11} aria-hidden="true" />{t("apps.denied")}</span>}
                      </span>
                    </td>
                    <td className="py-1.5 text-right">
                      {p.installed ? <Pill tone="ok">{t("apps.installedTag")}</Pill> : <span className="text-caption text-muted">—</span>}
                    </td>
                    <td className="py-1.5 text-right">
                      {p.installed ? (
                        <span className="inline-flex items-center gap-2">
                          {routeForPackage(catalog, p.name) && (
                            <a href={routeForPackage(catalog, p.name)} className="inline-flex items-center gap-1 text-small text-accent ring-focus hover:underline">
                              {t("apps.open")}<ArrowUpRight size={13} aria-hidden="true" />
                            </a>
                          )}
                          <Button
                            size="sm"
                            variant="secondary"
                            disabled={p.denied}
                            loading={pkgBusy === p.name}
                            onClick={() => setConfirmRemove(p)}
                          >
                            <Trash2 size={13} aria-hidden="true" />
                            {t("apps.remove")}
                          </Button>
                        </span>
                      ) : (
                        <Button
                          size="sm"
                          disabled={p.denied || running}
                          loading={pkgBusy === p.name}
                          onClick={() => void installPkg(p)}
                        >
                          {t("apps.install")}
                        </Button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </>
        )}
      </Card>

      <ConfirmDialog
        open={!!confirmRemove}
        title={t("apps.removeTitle", { name: confirmRemove?.name ?? "" })}
        consequence={t("apps.removeBody")}
        confirmLabel={t("apps.remove")}
        onClose={() => setConfirmRemove(undefined)}
        onConfirm={() => { void removePkg(); }}
      />
    </div>
  );
}
