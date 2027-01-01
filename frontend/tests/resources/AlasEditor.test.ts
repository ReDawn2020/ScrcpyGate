import { mount } from '@vue/test-utils';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { session } from '../../src/app';
import AlasEditor from '../../src/resources/AlasEditor.vue';

describe('ReDawnUI shell', () => {
  afterEach(() => {
    session.is_admin = false;
    vi.useRealTimers();
  });

  it('uses only encoded public selectors and requests standalone handoff separately', async () => {
    const actions = document.createElement('div');
    actions.id = 'alas-actions';
    document.body.append(actions);
    const wrapper = mount(AlasEditor, { props: { config: 'Farm &ticket=x', deviceId: 'dev#a', inline: true } });
    const src = '/alas/embed/?config=Farm+%26ticket%3Dx&device_id=dev%23a';
    expect(wrapper.get('#alas-inline-frame').attributes('src')).toBe(src);
    expect(wrapper.find('button, a').exists()).toBe(false);
    expect(actions.querySelector('a')?.getAttribute('href')).toBe(src + '&standalone=1');
    expect(actions.querySelector('a')?.rel).toBe('noopener noreferrer');
    const first = wrapper.get('iframe').element;
    await wrapper.setProps({ config: 'Beta' });
    const second = wrapper.get('iframe').element;
    expect(second).not.toBe(first);
    await wrapper.setProps({ deviceId: 'b' });
    expect(wrapper.get('iframe').element).not.toBe(second);
    expect(wrapper.get('iframe').attributes('src')).toBe('/alas/embed/?config=Beta&device_id=b');
    expect(actions.querySelector('a')?.getAttribute('href')).toBe('/alas/embed/?config=Beta&device_id=b&standalone=1');
    actions.querySelector('button')!.click();
    await wrapper.vm.$nextTick();
    expect(wrapper.emitted('refresh')).toHaveLength(1);
    wrapper.unmount();
    expect(actions.childElementCount).toBe(0);
    actions.remove();
  });

  it('permits only admins to open an unbound instance or the empty native landing page', async () => {
    session.is_admin = true;
    const wrapper = mount(AlasEditor, { props: { config: 'alpha' } });
    expect(wrapper.get('#alas-float-frame').attributes('src')).toBe('/alas/embed/?config=alpha');
    await wrapper.setProps({ config: '' });
    expect(wrapper.get('iframe').attributes('src')).toBe('/alas/embed/');
    expect(wrapper.get('a').attributes('href')).toBe('/alas/embed/?standalone=1');
    session.is_admin = false;
    await wrapper.vm.$nextTick();
    expect(wrapper.find('iframe, a').exists()).toBe(false);
    await wrapper.setProps({ config: 'alpha' });
    expect(wrapper.find('iframe, a').exists()).toBe(false);
    wrapper.unmount();
  });

  it('selects only the local panel document when the Gate advertises scoped JSON', () => {
    vi.stubGlobal('RedawnClient', { panel: true });
    // Android WebView 110 has URLSearchParams, but no size property.
    vi.spyOn(URLSearchParams.prototype, 'size', 'get').mockReturnValue(undefined as unknown as number);
    const editor = mount(AlasEditor, { props: { config: 'Farm &X', deviceId: 'tablet' } });
    expect(editor.get('iframe').attributes('src')).toBe('/alas/embed/proxy/client.html?config=Farm+%26X&device_id=tablet');
    expect(editor.get('a').attributes('href')).toBe('/alas/embed/?config=Farm+%26X&device_id=tablet&standalone=1');
    editor.unmount();
  });

  it('rejects a non-shell response, retries and times out a hung shell', async () => {
    vi.useFakeTimers();
    const wrapper = mount(AlasEditor, { props: { config: 'alpha', deviceId: 'a' } });
    await wrapper.get('iframe').trigger('load');
    expect(wrapper.find('[role="alert"]').exists()).toBe(true);
    await wrapper.get('button').trigger('click');
    expect(wrapper.emitted('refresh')).toHaveLength(1);
    expect(wrapper.find('iframe').exists()).toBe(true);
    await vi.advanceTimersByTimeAsync(25000);
    expect(wrapper.find('iframe').exists()).toBe(false);
    await wrapper.get('button').trigger('click');
    const shell = document.implementation.createHTMLDocument();
    shell.body.innerHTML = '<iframe id="alasFrame"></iframe>';
    Object.defineProperty(wrapper.get('iframe').element, 'contentDocument', { value: shell });
    await wrapper.get('iframe').trigger('load');
    await vi.advanceTimersByTimeAsync(25000);
    expect(wrapper.get('iframe').attributes('aria-busy')).toBe('false');
    wrapper.unmount();
  });
});
