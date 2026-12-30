# Say what a parameter takes

> File: [`parameters.yaml`](../../examples/guide/parameters.yaml)

A step's `params` are the values it runs with. A run or a sweep can give others.
`spec.parameters` says, by name, what those may be:

```yaml
  parameters:
    learning_rate:
      description: Step size of the optimizer.
      type: number
      min: 0.0001
      max: 1
    epochs:
      type: integer
      min: 1
    optimizer:
      description: Adam needs less tuning.
      type: string
      choices: [adam, sgd]
```

| Field | Meaning |
|---|---|
| `description` | Shown beside the parameter in the Run and New Sweep forms |
| `type` | `string`, `integer`, `number` or `boolean`; without it, any value |
| `min`, `max` | The range, both ends included; for `integer` and `number` |
| `choices` | The only values it takes; the forms offer them as a list |

All fields are optional. The value itself stays in the step's `params`; there is
no default here.

- A run with a wrong value does not start, and the message names every one. A
  sweep starts none of its runs when one of them has a wrong value. A schedule
  with one is not created.
- A pipeline that declares parameters also refuses a name that is neither
  declared nor in a step's `params`, such as a misspelled one. To let a command
  read a name no step lists, declare it.
- A pipeline without `spec.parameters` takes any name and value.
- A template whose own `params` break a declaration cannot be submitted.
- A rule between two parameters, such as "start is less than end", belongs in the
  step's command.

In the editor, write the declarations in the YAML tab. Design keeps them.
