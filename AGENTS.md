# Agents

## Design

UI is designed in Figma first, then built: the design is the spec.

- File: [Calibreno](https://www.figma.com/design/0trjwCnFvsrLybQSvRATvd/calibreno?node-id=2-7)
  (file key `0trjwCnFvsrLybQSvRATvd`).
- New screens go into that file, built from its components and variables;
  `internal/app/theme` and `internal/app/widgets` mirror them in code.
- Don't mock UI in HTML or elsewhere; design it in the Figma file.
