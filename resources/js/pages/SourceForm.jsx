import { Checkbox, Field, SettingsForm } from '../components/AdminFields';
import { PageHeading, Panel } from '../components/AdminUi';

export default function SourceForm({ values, editing, action, backUrl, webhookUrl }) {
    const secretPlaceholder = editing ? 'Leave blank to keep' : undefined;

    return <>
        <PageHeading title={editing ? 'Edit Git source' : 'Add Git source'} />
        <Panel narrow>
            <SettingsForm action={action} backUrl={backUrl} submit="Save Git source"
                checkboxes={['is_active', 'sync_enabled']} secrets={['access_token', 'webhook_secret']}>
                <Field label="Name" name="name" defaultValue={values.name ?? ''} required maxLength={100} />
                <Field label="Host type" name="source_type" as="select" defaultValue={values.source_type ?? 'github'}>
                    <option value="github">GitHub</option><option value="gitlab">GitLab</option>
                </Field>
                <Field label="API base URL" name="base_url" type="url" defaultValue={values.base_url ?? ''} required placeholder="https://gitlab.com/api/v4" />
                <Field label="Access token" name="access_token" type="password" autoComplete="new-password" placeholder={secretPlaceholder} />
                <Field label="Webhook secret" name="webhook_secret" type="password" autoComplete="new-password" placeholder={secretPlaceholder} />
                <Checkbox label="Active" name="is_active" checked={values.is_active} />
                <Checkbox label="Enable scheduled sync" name="sync_enabled" checked={values.sync_enabled} />
                {webhookUrl && <p className="text-break mb-0">Webhook: <code>{webhookUrl}</code></p>}
            </SettingsForm>
        </Panel>
    </>;
}
