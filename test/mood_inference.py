"""AI inference example with mood changes.

A tiny PyTorch model that infers a mood (happy / neutral / grumpy) from
numeric text features, then *changes its mood* over a sequence of
inferences: each prediction advances an internal "emotional phase" that
oscillates a bias on the output logits, so the model swings between
moods as you keep talking to it.

Run:  .venv/bin/python mood_inference.py
"""

import math

import torch
import torch.nn as nn
import torch.nn.functional as F

torch.manual_seed(42)

MOODS = ["happy", "neutral", "grumpy"]

# Feature vector: [positivity, energy, exclamation_count, question_count]
TRAIN_DATA = torch.tensor([
    [0.9, 0.8, 3.0, 0.0],  # happy
    [0.8, 0.9, 2.0, 0.0],  # happy
    [0.5, 0.5, 0.0, 0.0],  # neutral
    [0.4, 0.4, 0.0, 1.0],  # neutral
    [0.1, 0.2, 0.0, 0.0],  # grumpy
    [0.0, 0.1, 0.0, 2.0],  # grumpy
], dtype=torch.float32)
TRAIN_LABELS = torch.tensor([0, 0, 1, 1, 2, 2])


class MoodNet(nn.Module):
    """3-layer MLP mapping text features -> mood logits."""

    def __init__(self) -> None:
        super().__init__()
        self.net = nn.Sequential(
            nn.Linear(4, 16),
            nn.ReLU(),
            nn.Linear(16, 16),
            nn.ReLU(),
            nn.Linear(16, len(MOODS)),
        )

    def forward(self, x: torch.Tensor) -> torch.Tensor:
        return self.net(x)


def train(model: MoodNet, epochs: int = 300) -> None:
    optimizer = torch.optim.Adam(model.parameters(), lr=0.01)
    for _ in range(epochs):
        optimizer.zero_grad()
        loss = F.cross_entropy(model(TRAIN_DATA), TRAIN_LABELS)
        loss.backward()
        optimizer.step()


class MoodyInference:
    """Wraps the model and lets its mood swing as it makes predictions."""

    def __init__(self, model: MoodNet, amplitude: float = 8.0) -> None:
        self.model = model
        self.model.eval()
        # Persistent mood state: an additive bias on the output logits that
        # oscillates over time, so the model cycles through moods.
        self.amplitude = amplitude
        self.phase = 0.0
        self.step_size = 0.9
        self.history: list[str] = []

    @torch.no_grad()
    def infer(self, features: torch.Tensor) -> str:
        swing = self.amplitude * torch.sin(torch.tensor(self.phase))
        # Happy boosted when swing > 0, grumpy boosted when swing < 0.
        mood_bias = torch.stack([swing, torch.zeros(()), -swing])
        logits = self.model(features) + mood_bias
        mood = MOODS[int(logits.argmax())]
        self.history.append(mood)

        # Mood change: advance the emotional cycle each inference.
        self.phase += self.step_size
        return mood


def main() -> None:
    model = MoodNet()
    train(model)
    print(f"Trained MoodNet | final loss: "
          f"{F.cross_entropy(model(TRAIN_DATA), TRAIN_LABELS).item():.4f}\n")

    engine = MoodyInference(model)

    # Same input, repeated over time -> mood visibly changes.
    sample = torch.tensor([0.5, 0.5, 1.0, 0.0])  # ambiguous input
    print("Same ambiguous input, 10 inferences in a row:")
    for i in range(1, 11):
        mood = engine.infer(sample)
        swing = engine.amplitude * math.sin(engine.phase - engine.step_size)
        print(f"  step {i:2d}: {mood:>7}   swing: {swing:+.2f} "
              f"(phase {engine.phase:.1f})")

    print(f"\nMood history: {' -> '.join(engine.history)}")


if __name__ == "__main__":
    main()
