import { useState } from 'react';
import { Checkbox, Field, SettingsForm } from '../components/AdminFields';
import { PageHeading, Panel } from '../components/AdminUi';

const gitLabApiPath = '/api/v4';
const gitLabComApi = `https://gitlab.com${gitLabApiPath}`;
const selfManagedGitLab = 'gitlab-self-managed';

function suggestGitLabApi(instanceUrl) {
    let url;
    try {
        url = new URL(instanceUrl.trim());
    } catch {
        return '';
    }

    if (!['https:'].includes(url.protocol) || url.username || url.password || url.search || url.hash) {
        return '';
    }

    const path = url.pathname.replace(/\/+$/, '');
    return `${url.origin}${path.endsWith(gitLabApiPath) ? path : path + gitLabApiPath}`;
}

export default function SourceForm({ values, editing, action, backUrl, webhookUrl }) {
    const secretPlaceholder = editing ? 'Leave blank to keep' : undefined;
    const savedBaseUrl = values.base_url ?? '';
    const savedHostType = values.source_type === 'gitlab' && savedBaseUrl && savedBaseUrl !== gitLabComApi
        ? selfManagedGitLab : values.source_type ?? 'github';
    const [hostType, setHostType] = useState(savedHostType);
    const [instanceUrl, setInstanceUrl] = useState(savedHostType === selfManagedGitLab && savedBaseUrl.endsWith(gitLabApiPath)
        ? savedBaseUrl.slice(0, -gitLabApiPath.length) : '');
    const [apiOverrides, setApiOverrides] = useState(savedBaseUrl ? { [savedHostType]: savedBaseUrl } : {});
    const isSelfManaged = hostType === selfManagedGitLab;
    const suggestedApi = isSelfManaged ? suggestGitLabApi(instanceUrl) : hostType === 'gitlab' ? gitLabComApi : 'https://api.github.com';

    return <>
        <PageHeading title={editing ? 'Edit Git source' : 'Add Git source'} />
        <Panel narrow>
            <SettingsForm action={action} method={editing ? 'PATCH' : 'POST'} backUrl={backUrl} submit="Save Git source"
                checkboxes={['is_active', 'sync_enabled']} secrets={['access_token', 'webhook_secret']}>
                <Field label="Name" name="name" defaultValue={values.name ?? ''} required maxLength={100} />
                <Field label="Host type" as="select" value={hostType} onChange={(event) => setHostType(event.target.value)}>
                    <option value="github">GitHub</option>
                    <option value="gitlab">GitLab.com</option>
                    <option value={selfManagedGitLab}>GitLab (self-managed)</option>
                </Field>
                <input type="hidden" name="source_type" value={isSelfManaged ? 'gitlab' : hostType} />
                {isSelfManaged && <Field label="GitLab instance URL" type="url" value={instanceUrl}
                    placeholder="https://gitlab.example.com" onChange={(event) => {
                        setInstanceUrl(event.target.value);
                        setApiOverrides((overrides) => ({ ...overrides, [selfManagedGitLab]: undefined }));
                    }} />}
                <Field label="API base URL" name="base_url" type="url" value={apiOverrides[hostType] ?? suggestedApi}
                    onChange={(event) => {
                        const apiUrl = event.target.value;
                        setApiOverrides((overrides) => ({ ...overrides, [hostType]: apiUrl }));
                    }} required />
                <Field label="Access token" name="access_token" type="password" autoComplete="new-password" placeholder={secretPlaceholder} />
                <Field label="Webhook secret" name="webhook_secret" type="password" autoComplete="new-password" placeholder={secretPlaceholder} />
                <Checkbox label="Active" name="is_active" checked={values.is_active} />
                <Checkbox label="Enable scheduled sync" name="sync_enabled" checked={values.sync_enabled} />
                {webhookUrl && <p className="text-break mb-0">Webhook: <code>{webhookUrl}</code></p>}
            </SettingsForm>
        </Panel>
    </>;
}
