import { Checkbox, Field, SettingsForm } from '../components/AdminFields';
import { PageHeading, Panel, PostButton } from '../components/AdminUi';

const numericFields = {
    max_tokens_per_request: ['Max output tokens', '1'],
    temperature: ['Temperature', '0.01'],
    input_cost_per_million: ['Input USD per million tokens', '0.0001'],
    output_cost_per_million: ['Output USD per million tokens', '0.0001'],
};

export default function ProviderForm({ values, editing, action, backUrl, types, openCodeEndpoints, reasoningEfforts, connection }) {
    return <>
        <PageHeading title={editing ? 'Edit AI provider' : 'Add AI provider'} />
        <Panel narrow>
            <SettingsForm action={action} method={editing ? 'PATCH' : 'POST'} backUrl={backUrl} submit="Save provider" checkboxes={['is_active', 'is_default', 'opencode_clear_headers']} numbers={Object.keys(numericFields)}
                secrets={['api_key', 'opencode_headers']}>
                <Field label="Name" name="name" required maxLength={100} defaultValue={values.name ?? ''} />
                <Field label="Provider type" name="provider_type" as="select" defaultValue={values.provider_type ?? types[0]}>
                    {types.map((type) => <option key={type}>{type}</option>)}
                </Field>
                <Field label="Model" name="model_name" required defaultValue={values.model_name ?? ''} />
                <Field label="API base URL" name="api_base_url" type="url" list="opencode-endpoints" defaultValue={values.api_base_url ?? ''} />
                <datalist id="opencode-endpoints">{openCodeEndpoints.map((endpoint) => <option value={endpoint} key={endpoint} />)}</datalist>
                <Field label="API key" name="api_key" type="password" autoComplete="new-password"
                    placeholder={editing ? 'Leave blank to keep for the same endpoint' : undefined} />
                <fieldset className="admin-fields border rounded p-3">
                    <legend className="float-none w-auto fs-6 fw-semibold px-1 mb-0">OpenCode settings</legend>
                    <p className="mb-0">Applies only to the <code>opencode</code> provider type. Use <code>provider/model</code> in the Model field.</p>
                    <Field label="Connection" name="opencode_transport" as="select" defaultValue={values.opencode_transport ?? ''}>
                        <option value="">Use existing worker configuration</option>
                        <option value="responses">Configure here: OpenAI Responses API</option>
                        <option value="chat">Configure here: OpenAI Chat Completions API</option>
                    </Field>
                    <small>For a connection configured here, enter an approved HTTPS base URL and API key above. For a connection configured on disk, leave them blank.</small>
                    <Field label="Reasoning effort" name="opencode_reasoning_effort" as="select" defaultValue={values.opencode_reasoning_effort ?? ''}>
                        <option value="">Provider default</option>
                        {reasoningEfforts.map((effort) => <option key={effort}>{effort}</option>)}
                    </Field>
                    <Field label="Gateway headers (secret, JSON object)" name="opencode_headers" as="textarea"
                        rows={2} autoComplete="off" spellCheck={false} placeholder={'{"x-gateway-header":"value"}'} />
                    <small>Leave headers blank to keep them for this endpoint. Saved secret values are never shown.</small>
                    <Checkbox name="opencode_clear_headers" label="Clear saved gateway headers" />
                </fieldset>
                <div className="admin-field-grid">
                    {Object.entries(numericFields).map(([name, [label, step]]) => <Field key={name} name={name} label={label}
                        type="number" min={0} step={step} required defaultValue={values[name]} />)}
                </div>
                <Field label="System prompt" name="system_prompt" as="textarea" rows={3} defaultValue={values.system_prompt ?? ''} />
                <Field label="Review prompt template" name="review_prompt_template" as="textarea" rows={4} defaultValue={values.review_prompt_template ?? ''} />
                <small>Template placeholders: <code>{'{title}'}</code>, <code>{'{description}'}</code>, <code>{'{changes}'}</code>.</small>
                <Checkbox label="Active" name="is_active" checked={values.is_active} />
                <Checkbox label="Default provider" name="is_default" checked={values.is_default} />
            </SettingsForm>
        </Panel>
        {connection && <Panel title="Connection test" narrow>
            <p>Save changes before testing. The worker makes a small model request without sending repository code.</p>
            {connection.lastTest && <p>Last test: <strong>{connection.lastTest.status}</strong> ({connection.lastTest.time})
                {connection.lastTest.error && ` — ${connection.lastTest.error}`}</p>}
            {connection.testUrl && <PostButton action={connection.testUrl}>Test connection</PostButton>}
        </Panel>}
    </>;
}
