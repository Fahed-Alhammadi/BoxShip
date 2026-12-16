import { Navigate, Route, Routes } from "react-router";
import { HostLayout } from "./components/HostLayout";
import { Layout } from "./components/Layout";
import { lazyPage } from "./lazyPage";
import { ForgotPasswordPage } from "./pages/ForgotPasswordPage";
import { HostsPage } from "./pages/HostsPage";
import { LoginPage } from "./pages/LoginPage";
import { ResetPasswordPage } from "./pages/ResetPasswordPage";

// Every page except the first screens (sign-in, its two password pages and the host list) loads
// on demand; the Suspense fallback lives in Layout and HostLayout.
const AdoptPage = lazyPage(() => import("./pages/stacks/AdoptPage"), "AdoptPage");
const AboutPage = lazyPage(() => import("./pages/AboutPage"), "AboutPage");
const LicensePage = lazyPage(() => import("./pages/LicensePages"), "LicensePage");
const ThirdPartyLicensesPage = lazyPage(() => import("./pages/LicensePages"), "ThirdPartyLicensesPage");
const AccountPage = lazyPage(() => import("./pages/AccountPage"), "AccountPage");
const ChangePasswordPage = lazyPage(() => import("./pages/account/ChangePasswordPage"), "ChangePasswordPage");
const ContainerDetailPage = lazyPage(() => import("./pages/containers/ContainerDetailPage"), "ContainerDetailPage");
const ContainerFormPage = lazyPage(() => import("./pages/containers/ContainerFormPage"), "ContainerFormPage");
const ContainersPage = lazyPage(() => import("./pages/containers/ContainersPage"), "ContainersPage");
const BoxShipUpdatesPage = lazyPage(() => import("./pages/settings/BoxShipUpdatesPage"), "BoxShipUpdatesPage");
const ExternalStackPage = lazyPage(() => import("./pages/stacks/ExternalStackPage"), "ExternalStackPage");
const EmailSettingsPage = lazyPage(() => import("./pages/settings/EmailSettingsPage"), "EmailSettingsPage");
const EventsPage = lazyPage(() => import("./pages/EventsPage"), "EventsPage");
const HostGpusPage = lazyPage(() => import("./pages/gpus/HostGpusPage"), "HostGpusPage");
const HostMetricsPage = lazyPage(() => import("./pages/metrics/HostMetricsPage"), "HostMetricsPage");
const HostOverviewPage = lazyPage(() => import("./pages/HostOverviewPage"), "HostOverviewPage");
const HostSettingsPage = lazyPage(() => import("./pages/hosts/HostSettingsPage"), "HostSettingsPage");
const HostUpdatesPage = lazyPage(() => import("./pages/updates/HostUpdatesPage"), "HostUpdatesPage");
const ImageBuildPage = lazyPage(() => import("./pages/images/ImageBuildPage"), "ImageBuildPage");
const ImageDetailPage = lazyPage(() => import("./pages/images/ImageDetailPage"), "ImageDetailPage");
const ImagesPage = lazyPage(() => import("./pages/images/ImagesPage"), "ImagesPage");
const NetworkDetailPage = lazyPage(() => import("./pages/networks/NetworkDetailPage"), "NetworkDetailPage");
const NetworksPage = lazyPage(() => import("./pages/networks/NetworksPage"), "NetworksPage");
const PortsPage = lazyPage(() => import("./pages/ports/PortsPage"), "PortsPage");
const RegistriesPage = lazyPage(() => import("./pages/registries/RegistriesPage"), "RegistriesPage");
const RegistryDetailPage = lazyPage(() => import("./pages/registries/RegistryDetailPage"), "RegistryDetailPage");
const ServerSettingsPage = lazyPage(() => import("./pages/ServerSettingsPage"), "ServerSettingsPage");
const SettingsPage = lazyPage(() => import("./pages/SettingsPage"), "SettingsPage");
const StackEditorPage = lazyPage(() => import("./pages/stacks/StackEditorPage"), "StackEditorPage");
const StacksPage = lazyPage(() => import("./pages/stacks/StacksPage"), "StacksPage");
const TeamDetailPage = lazyPage(() => import("./pages/users/TeamDetailPage"), "TeamDetailPage");
const TemplateDetailPage = lazyPage(() => import("./pages/templates/TemplateDetailPage"), "TemplateDetailPage");
const TemplatesPage = lazyPage(() => import("./pages/templates/TemplatesPage"), "TemplatesPage");
const TwoFactorPage = lazyPage(() => import("./pages/account/TwoFactorPage"), "TwoFactorPage");
const UserDetailPage = lazyPage(() => import("./pages/users/UserDetailPage"), "UserDetailPage");
const UsersPage = lazyPage(() => import("./pages/users/UsersPage"), "UsersPage");
const VolumeDetailPage = lazyPage(() => import("./pages/volumes/VolumeDetailPage"), "VolumeDetailPage");
const VolumesPage = lazyPage(() => import("./pages/volumes/VolumesPage"), "VolumesPage");

export function App() {
  return (
    <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route path="/forgot-password" element={<ForgotPasswordPage />} />
      <Route path="/reset-password" element={<ResetPasswordPage />} />
      <Route element={<Layout />}>
        <Route index element={<HostsPage />} />
        <Route path="/hosts/:hostId" element={<HostLayout />}>
          <Route index element={<HostOverviewPage />} />
          <Route path="metrics" element={<HostMetricsPage />} />
          <Route path="gpus" element={<HostGpusPage />} />
          <Route path="containers" element={<ContainersPage />} />
          <Route path="containers/new" element={<ContainerFormPage mode="create" />} />
          <Route path="containers/:id" element={<ContainerDetailPage />} />
          <Route path="containers/:id/edit" element={<ContainerFormPage mode="edit" />} />
          <Route path="containers/:id/duplicate" element={<ContainerFormPage mode="duplicate" />} />
          {/* "_new" can never be a stack name (names start with a letter or digit). */}
          <Route path="stacks" element={<StacksPage />} />
          <Route path="stacks/_new" element={<StackEditorPage />} />
          <Route path="stacks/:name" element={<StackEditorPage />} />
          <Route path="stacks/external/:project" element={<ExternalStackPage />} />
          <Route path="stacks/external/:project/adopt" element={<AdoptPage />} />
          <Route path="images" element={<ImagesPage />} />
          <Route path="images/build" element={<ImageBuildPage />} />
          <Route path="images/:imageId" element={<ImageDetailPage />} />
          <Route path="updates" element={<HostUpdatesPage />} />
          <Route path="ports" element={<PortsPage />} />
          <Route path="networks" element={<NetworksPage />} />
          <Route path="networks/:networkId" element={<NetworkDetailPage />} />
          <Route path="volumes" element={<VolumesPage />} />
          <Route path="volumes/:name" element={<VolumeDetailPage />} />
          <Route path="templates" element={<TemplatesPage />} />
          <Route path="templates/:templateId" element={<TemplateDetailPage />} />
          <Route path="events" element={<EventsPage />} />
          <Route path="settings" element={<HostSettingsPage />} />
        </Route>
        <Route path="/settings" element={<SettingsPage />} />
        <Route path="/settings/account" element={<AccountPage />} />
        <Route path="/settings/account/password" element={<ChangePasswordPage />} />
        <Route path="/settings/account/two-factor" element={<TwoFactorPage />} />
        <Route path="/settings/server" element={<ServerSettingsPage />} />
        <Route path="/settings/email" element={<EmailSettingsPage />} />
        <Route path="/settings/users" element={<UsersPage />} />
        <Route path="/settings/users/:userId" element={<UserDetailPage />} />
        <Route path="/settings/teams/:teamId" element={<TeamDetailPage />} />
        <Route path="/settings/registries" element={<RegistriesPage />} />
        <Route path="/settings/registries/new" element={<RegistryDetailPage />} />
        <Route path="/settings/registries/:registryId" element={<RegistryDetailPage />} />
        <Route path="/settings/updates" element={<BoxShipUpdatesPage />} />
        <Route path="/settings/about" element={<AboutPage />} />
        <Route path="/settings/about/license" element={<LicensePage />} />
        <Route path="/settings/about/licenses" element={<ThirdPartyLicensesPage />} />
      </Route>
      <Route path="*" element={<Navigate to="/" replace />} />
    </Routes>
  );
}
