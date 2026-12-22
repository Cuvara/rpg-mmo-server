using System.Text;
using Shared.GameLogic.Components;
using Shared.GameLogic.Tests;
using Shared.GameLogic.World;

namespace Shared.GameLogic.Tests.Generator;

/// <summary>Encodes the flat geometry fields used by the template's 3D case classes.</summary>
internal static class GeneratorWorld3D
{
    private static string EncodeBoxes(params StaticBox[] boxes)
    {
        var sb = new StringBuilder();
        for (int i = 0; i < boxes.Length; i++)
        {
            if (i > 0) sb.Append(';');
            StaticBox b = boxes[i];
            sb.Append(GoldenVectors.Hex(b.MinX)).Append(',')
              .Append(GoldenVectors.Hex(b.MinY)).Append(',')
              .Append(GoldenVectors.Hex(b.MinZ)).Append(',')
              .Append(GoldenVectors.Hex(b.MaxX)).Append(',')
              .Append(GoldenVectors.Hex(b.MaxY)).Append(',')
              .Append(GoldenVectors.Hex(b.MaxZ));
        }

        return sb.ToString();
    }

    private static string EncodeFloats(float[] values) =>
        string.Join(",", values.Select(GoldenVectors.Hex));

    public static void SetGeometry(GeometryFields c, MapBounds bounds, StaticBox[] boxes, HeightField? hf)
    {
        c.minX = GoldenVectors.Hex(bounds.MinX);
        c.minY = GoldenVectors.Hex(bounds.MinY);
        c.maxX = GoldenVectors.Hex(bounds.MaxX);
        c.maxY = GoldenVectors.Hex(bounds.MaxY);
        c.boxes = EncodeBoxes(boxes);
        if (hf != null)
        {
            c.hfOriginX = GoldenVectors.Hex(hf.OriginX);
            c.hfOriginY = GoldenVectors.Hex(hf.OriginY);
            c.hfCell = GoldenVectors.Hex(hf.CellSize);
            c.hfCols = hf.Columns;
            c.hfRows = hf.Rows;
            c.hfHeights = EncodeFloats(hf.Heights.ToArray());
        }
        else
        {
            c.hfOriginX = c.hfOriginY = c.hfCell = c.hfHeights = "";
            c.hfCols = c.hfRows = 0;
        }
    }
}
