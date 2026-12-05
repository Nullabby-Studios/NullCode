# Mood Inference Example

A minimal PyTorch demo: a small MLP classifies text features into moods
(`happy` / `neutral` / `grumpy`), and a wrapper makes the model's mood
*swing* over a sequence of inferences by oscillating an additive bias on
the output logits.

## Setup

```sh
python3 -m venv .venv
.venv/bin/pip install torch numpy
```

## Run

```sh
.venv/bin/python mood_inference.py
```

Expected output: the same ambiguous input is classified 10 times, and the
predicted mood cycles through happy -> neutral -> grumpy as the internal
"emotional phase" advances.
