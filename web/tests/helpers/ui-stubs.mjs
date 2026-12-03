// Render application components without testing Naive UI's teleport/animation internals.
import { defineComponent, h } from 'vue'

function container(name) {
  return defineComponent({
    name,
    setup: (_, { slots, attrs }) => () => h('section', attrs, [slots.header?.(), slots['header-extra']?.(), slots.default?.()]),
  })
}

export const NCard = container('NCard')
export const NAlert = container('NAlert')
export const NPopconfirm = defineComponent({ setup: (_, { slots }) => () => h('section', [slots.trigger?.(), slots.default?.()]) })
export const NPopover = NPopconfirm
export const NTag = container('NTag')
export const NEmpty = defineComponent({
  setup: (_, { slots, attrs }) => () => h('section', attrs, [slots.default?.(), slots.extra?.()]),
})
export const NSpin = container('NSpin')
export const NRadio = container('NRadio')
export const NRadioGroup = container('NRadioGroup')
export const NProgress = container('NProgress')
export const NConfigProvider = container('NConfigProvider')
export const NDropdown = container('NDropdown')
export const NModal = defineComponent({
  inheritAttrs: false,
  props: { show: Boolean },
  setup: (props, { slots }) => () => props.show ? slots.default?.() : null,
})
export const NDrawer = NModal
export const NDrawerContent = defineComponent({
  setup: (_, { slots, attrs }) => () => h('section', attrs, [slots.default?.(), slots.footer?.()]),
})
export const NButton = defineComponent({
  props: ['attrType'],
  setup: (props, { slots, attrs }) => () => h('button', { ...attrs, type: props.attrType }, slots.default?.()),
})
export const NInput = defineComponent({
  props: ['value'],
  setup: (props, { attrs }) => () => h('input', { ...attrs, value: props.value }),
})
export const NInputNumber = NInput
export const NCheckbox = defineComponent({
  props: ['checked'],
  setup: (props, { attrs }) => () => h('input', { ...attrs, type: 'checkbox', checked: props.checked }),
})
export const NSelect = defineComponent({
  props: ['value', 'options'],
  setup: (props, { attrs }) => () => h('select', attrs,
    (props.options ?? []).map(option => h('option', { value: option.value }, option.label))),
})
export const NSwitch = defineComponent({
  props: ['value'],
  setup: (props, { attrs }) => () => h('button', { ...attrs, role: 'switch', 'aria-checked': props.value }, String(props.value)),
})
